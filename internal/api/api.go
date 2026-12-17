package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"netcap-mac/internal/generator"
	"netcap-mac/internal/model"
	"netcap-mac/internal/solver"
)

type Server struct {
	pool *pgxpool.Pool
}

func NewRouter(pool *pgxpool.Pool) http.Handler {
	s := &Server{pool: pool}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/networks", s.listNetworks)
	mux.HandleFunc("POST /api/networks/generate", s.generateNetwork)
	mux.HandleFunc("POST /api/networks", s.importNetwork)
	mux.HandleFunc("GET /api/networks/{id}", s.getNetwork)
	mux.HandleFunc("PUT /api/networks/{id}", s.updateNetwork)
	mux.HandleFunc("DELETE /api/networks/{id}", s.deleteNetwork)
	mux.HandleFunc("POST /api/networks/{id}/estimate", s.estimateNetwork)
	mux.HandleFunc("GET /api/networks/{id}/results", s.listResults)
	mux.HandleFunc("GET /api/cust", s.searchCust)
	mux.HandleFunc("GET /api/tariffs", s.listTariffs)
	return mux
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

func (s *Server) enrich(ctx context.Context, id int, name string, createdAt, updatedAt time.Time, doc model.NetworkDoc) (map[string]any, error) {
	rows, err := s.pool.Query(ctx, `SELECT sub_id, cname, tariff, origin FROM netcap2.v_subscribers WHERE network_id=$1 ORDER BY sub_id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type subInfo struct{ cname, tariff, origin string }
	info := make(map[int]subInfo)
	for rows.Next() {
		var sid int
		var si subInfo
		if err := rows.Scan(&sid, &si.cname, &si.tariff, &si.origin); err == nil {
			info[sid] = si
		}
	}
	for i := range doc.Subscribers {
		if si, ok := info[doc.Subscribers[i].ID]; ok {
			doc.Subscribers[i].CName = si.cname
			doc.Subscribers[i].Tariff = si.tariff
			doc.Subscribers[i].Origin = si.origin
		}
	}

	var lastPayload json.RawMessage
	_ = s.pool.QueryRow(ctx, `SELECT payload FROM netcap2.result WHERE network_id=$1 ORDER BY id DESC LIMIT 1`, id).Scan(&lastPayload)

	var lastResult any
	if len(lastPayload) > 0 {
		_ = json.Unmarshal(lastPayload, &lastResult)
	}

	return map[string]any{
		"id":          id,
		"name":        name,
		"created_at":  createdAt,
		"updated_at":  updatedAt,
		"lastResult":  lastResult,
		"nodes":       doc.Nodes,
		"links":       doc.Links,
		"subscribers": doc.Subscribers,
		"meta":        doc.Meta,
	}, nil
}

func (s *Server) loadNetwork(ctx context.Context, id int) (string, time.Time, time.Time, model.NetworkDoc, error) {
	var name string
	var createdAt, updatedAt time.Time
	var doc model.NetworkDoc
	err := s.pool.QueryRow(ctx, `SELECT name, created_at, updated_at, doc FROM netcap2.network WHERE id=$1`, id).
		Scan(&name, &createdAt, &updatedAt, &doc)
	return name, createdAt, updatedAt, doc, err
}

func (s *Server) listNetworks(w http.ResponseWriter, r *http.Request) {
	rows, err := s.pool.Query(r.Context(), `
		SELECT n.id, n.name, n.created_at, n.updated_at,
			jsonb_array_length(n.doc->'nodes'), jsonb_array_length(n.doc->'links'),
			jsonb_array_length(n.doc->'subscribers'), n.doc->'meta',
			(SELECT jsonb_build_object('optimistic', r.optimistic, 'realistic', r.realistic, 'mode', r.mode, 'status', r.status)
			 FROM netcap2.result r WHERE r.network_id = n.id ORDER BY r.id DESC LIMIT 1)
		FROM netcap2.network n ORDER BY n.id DESC`)
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	defer rows.Close()

	res := []map[string]any{}
	for rows.Next() {
		var id, nodes, links, subs int
		var name string
		var createdAt, updatedAt time.Time
		var meta, last json.RawMessage
		if err := rows.Scan(&id, &name, &createdAt, &updatedAt, &nodes, &links, &subs, &meta, &last); err != nil {
			writeErr(w, 500, err)
			return
		}
		var m, l any
		_ = json.Unmarshal(meta, &m)
		_ = json.Unmarshal(last, &l)
		res = append(res, map[string]any{
			"id": id, "name": name, "created_at": createdAt, "updated_at": updatedAt,
			"nodes": nodes, "links": links, "subscribers": subs, "meta": m, "last": l,
		})
	}
	writeJSON(w, 200, res)
}

func (s *Server) generateNetwork(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	toInt := func(k string, def int) int {
		v, ok := body[k]
		if !ok || v == nil || v == "" {
			return def
		}
		switch x := v.(type) {
		case float64:
			return int(x)
		case string:
			if n, err := strconv.Atoi(x); err == nil {
				return n
			}
		}
		return def
	}
	toFloat := func(k string, def float64) float64 {
		v, ok := body[k]
		if !ok || v == nil || v == "" {
			return def
		}
		switch x := v.(type) {
		case float64:
			return x
		case string:
			if f, err := strconv.ParseFloat(x, 64); err == nil {
				return f
			}
		}
		return def
	}

	name, _ := body["name"].(string)
	if name == "" {
		name = "Сеть"
	}
	tariff, _ := body["tariff"].(string)
	var seedPtr *int64
	if sv, ok := body["seed"]; ok && sv != nil && sv != "" {
		v := int64(toInt("seed", 0))
		seedPtr = &v
	}

	topo := generator.Generate(generator.Params{
		Nodes:    toInt("nodes", 14),
		Gateways: toInt("gateways", 3),
		Degree:   toFloat("degree", 3),
		Seed:     seedPtr,
	})
	var edges []int
	for _, n := range topo.Nodes {
		if n.Type == "edge" {
			edges = append(edges, n.ID)
		}
	}

	subLimit := toInt("subscribers", 24)
	var rows pgx.Rows
	var err error
	if tariff != "" {
		rows, err = s.pool.Query(r.Context(), `SELECT c.cust_id, p.guaranteed, p.requested, p.weight FROM public.cust c JOIN netcap2.tariff_profile p USING (tariff) WHERE c.tariff=$2 ORDER BY random() LIMIT $1`, subLimit, tariff)
	} else {
		rows, err = s.pool.Query(r.Context(), `SELECT c.cust_id, p.guaranteed, p.requested, p.weight FROM public.cust c JOIN netcap2.tariff_profile p USING (tariff) ORDER BY random() LIMIT $1`, subLimit)
	}
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	defer rows.Close()

	subs := []model.Subscriber{}
	for i := 0; rows.Next(); i++ {
		var cid int
		var g, req, wt float64
		if err := rows.Scan(&cid, &g, &req, &wt); err != nil {
			writeErr(w, 500, err)
			return
		}
		rq := req
		subs = append(subs, model.Subscriber{
			ID: i + 1, CustID: cid, Node: edges[i%len(edges)],
			Guaranteed: g, Requested: &rq, Weight: wt,
		})
	}
	topo.Subscribers = subs
	topo.Meta["generator"] = "growth"
	topo.Meta["params"] = body

	var id int
	var createdAt, updatedAt time.Time
	err = s.pool.QueryRow(r.Context(), `INSERT INTO netcap2.network(name, doc) VALUES ($1,$2) RETURNING id, created_at, updated_at`, name, topo).
		Scan(&id, &createdAt, &updatedAt)
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	out, err := s.enrich(r.Context(), id, name, createdAt, updatedAt, topo)
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	writeJSON(w, 200, out)
}

func (s *Server) importNetwork(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name        string             `json:"name"`
		Nodes       []model.Node       `json:"nodes"`
		Links       []model.Link       `json:"links"`
		Subscribers []model.Subscriber `json:"subscribers"`
		Meta        map[string]any     `json:"meta"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, err)
		return
	}
	if req.Name == "" {
		req.Name = "Импорт"
	}
	if req.Meta == nil {
		req.Meta = map[string]any{}
	}
	req.Meta["source"] = "import"
	doc := model.NetworkDoc{Nodes: req.Nodes, Links: req.Links, Subscribers: req.Subscribers, Meta: req.Meta}

	var id int
	var createdAt, updatedAt time.Time
	err := s.pool.QueryRow(r.Context(), `INSERT INTO netcap2.network(name, doc) VALUES ($1,$2) RETURNING id, created_at, updated_at`, req.Name, doc).
		Scan(&id, &createdAt, &updatedAt)
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	out, err := s.enrich(r.Context(), id, req.Name, createdAt, updatedAt, doc)
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	writeJSON(w, 200, out)
}

func (s *Server) getNetwork(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.Atoi(r.PathValue("id"))
	name, createdAt, updatedAt, doc, err := s.loadNetwork(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		writeErr(w, 404, errors.New("Сеть не найдена"))
		return
	}
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	out, err := s.enrich(r.Context(), id, name, createdAt, updatedAt, doc)
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	writeJSON(w, 200, out)
}

func (s *Server) updateNetwork(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.Atoi(r.PathValue("id"))
	_, _, _, curDoc, err := s.loadNetwork(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		writeErr(w, 404, errors.New("Сеть не найдена"))
		return
	}
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	var body struct {
		Name        *string            `json:"name"`
		Nodes       []model.Node       `json:"nodes"`
		Links       []model.Link       `json:"links"`
		Subscribers []model.Subscriber `json:"subscribers"`
		Meta        map[string]any     `json:"meta"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, 400, err)
		return
	}
	doc := curDoc
	if body.Nodes != nil {
		doc.Nodes = body.Nodes
	}
	if body.Links != nil {
		doc.Links = body.Links
	}
	if body.Subscribers != nil {
		doc.Subscribers = body.Subscribers
	}
	if body.Meta != nil {
		doc.Meta = body.Meta
	}
	for _, sub := range doc.Subscribers {
		if sub.Requested != nil && *sub.Requested < sub.Guaranteed {
			writeErr(w, 400, fmt.Errorf("Абонент %d: запрос меньше договора", sub.ID))
			return
		}
	}
	if _, err := s.pool.Exec(r.Context(), `UPDATE netcap2.network SET doc=$2, name=COALESCE($3, name) WHERE id=$1`, id, doc, body.Name); err != nil {
		writeErr(w, 500, err)
		return
	}
	name, createdAt, updatedAt, newDoc, _ := s.loadNetwork(r.Context(), id)
	out, _ := s.enrich(r.Context(), id, name, createdAt, updatedAt, newDoc)
	writeJSON(w, 200, out)
}

func (s *Server) deleteNetwork(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.Atoi(r.PathValue("id"))
	if _, err := s.pool.Exec(r.Context(), `DELETE FROM netcap2.network WHERE id=$1`, id); err != nil {
		writeErr(w, 500, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) estimateNetwork(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.Atoi(r.PathValue("id"))
	_, _, _, doc, err := s.loadNetwork(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		writeErr(w, 404, errors.New("Сеть не найдена"))
		return
	}
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	req := struct {
		Mode      string `json:"mode"`
		DemandCap bool   `json:"demandCap"`
	}{Mode: "equal", DemandCap: true}
	_ = json.NewDecoder(r.Body).Decode(&req)

	res := solver.Estimate(doc, req.Mode, req.DemandCap)
	_, err = s.pool.Exec(r.Context(), `
		INSERT INTO netcap2.result(network_id, mode, status, optimistic, realistic, total_flow, elapsed_ms, payload)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
		id, req.Mode, res.Status, res.Optimistic, res.Realistic, res.TotalFlow, res.ElapsedMs, res)
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	writeJSON(w, 200, res)
}

func (s *Server) listResults(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.Atoi(r.PathValue("id"))
	rows, err := s.pool.Query(r.Context(), `
		SELECT id, computed_at, mode, status, optimistic, realistic, total_flow, elapsed_ms, payload->>'demandCap'
		FROM netcap2.result WHERE network_id=$1 ORDER BY id DESC LIMIT 30`, id)
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	defer rows.Close()

	out := []map[string]any{}
	for rows.Next() {
		var rid, ms int
		var at time.Time
		var mode, status string
		var opt, real, tf *float64
		var dcap *string
		if err := rows.Scan(&rid, &at, &mode, &status, &opt, &real, &tf, &ms, &dcap); err != nil {
			writeErr(w, 500, err)
			return
		}
		out = append(out, map[string]any{
			"id": rid, "computed_at": at, "mode": mode, "status": status,
			"optimistic": opt, "realistic": real, "total_flow": tf, "elapsed_ms": ms, "demand_cap": dcap,
		})
	}
	writeJSON(w, 200, out)
}

func (s *Server) searchCust(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	rows, err := s.pool.Query(r.Context(), `
		SELECT c.cust_id, c.cname, c.tariff, c.origin, p.guaranteed, p.requested, p.weight
		FROM public.cust c JOIN netcap2.tariff_profile p USING (tariff)
		WHERE c.cname ILIKE $1 OR c.cust_id::text = $2 ORDER BY c.cust_id LIMIT 15`, "%"+q+"%", q)
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	defer rows.Close()

	out := []map[string]any{}
	for rows.Next() {
		var cid int
		var cname, tariff, origin string
		var g, req, wt float64
		if err := rows.Scan(&cid, &cname, &tariff, &origin, &g, &req, &wt); err != nil {
			writeErr(w, 500, err)
			return
		}
		out = append(out, map[string]any{
			"cust_id": cid, "cname": cname, "tariff": tariff, "origin": origin,
			"guaranteed": g, "requested": req, "weight": wt,
		})
	}
	writeJSON(w, 200, out)
}

func (s *Server) listTariffs(w http.ResponseWriter, r *http.Request) {
	rows, err := s.pool.Query(r.Context(), `SELECT t.tariff, t.month_fee, t.minutes, p.guaranteed, p.requested, p.weight FROM netcap2.tariff_profile p JOIN public.tariffs t USING (tariff) ORDER BY p.guaranteed`)
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	defer rows.Close()

	out := []map[string]any{}
	for rows.Next() {
		var tariff string
		var fee, g, req, wt float64
		var mins int
		if err := rows.Scan(&tariff, &fee, &mins, &g, &req, &wt); err != nil {
			writeErr(w, 500, err)
			return
		}
		out = append(out, map[string]any{
			"tariff": tariff, "month_fee": fee, "minutes": mins,
			"guaranteed": g, "requested": req, "weight": wt,
		})
	}
	writeJSON(w, 200, out)
}
