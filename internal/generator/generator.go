package generator

import (
	"math"
	"sort"
	"time"

	"netcap-mac/internal/model"
)

func mulberry32(seed uint32) func() float64 {
	a := seed
	return func() float64 {
		a += 0x6D2B79F5
		t := (a ^ (a >> 15)) * (1 | a)
		t = (t + (t^(t>>7))*(61|t)) ^ t
		return float64(t^(t>>14)) / 4294967296.0
	}
}

type Params struct {
	Nodes    int
	Gateways int
	Seed     *int64
	Degree   float64
}

func Generate(p Params) model.NetworkDoc {
	if p.Nodes <= 0 {
		p.Nodes = 14
	}
	if p.Gateways <= 0 {
		p.Gateways = 3
	}
	if p.Degree <= 0 {
		p.Degree = 3
	}
	seedVal := time.Now().UnixMilli() % 1_000_000_000
	if p.Seed != nil {
		seedVal = *p.Seed
	}
	rnd := mulberry32(uint32(seedVal))
	pick := func(arr []float64) float64 { return arr[int(rnd()*float64(len(arr)))] }

	nodes := make([]model.Node, p.Nodes)
	deg := make(map[int]int, p.Nodes)
	for i := 1; i <= p.Nodes; i++ {
		nodes[i-1] = model.Node{ID: i}
		deg[i] = 0
	}

	var links []model.Link
	addLink := func(a, b int) bool {
		if a == b {
			return false
		}
		for _, l := range links {
			if (l.From == a && l.To == b) || (l.From == b && l.To == a) {
				return false
			}
		}
		links = append(links, model.Link{
			ID:       len(links) + 1,
			From:     a,
			To:       b,
			Capacity: pick([]float64{500, 1000, 2000}),
		})
		deg[a]++
		deg[b]++
		return true
	}

	// Рост графа
	for i := p.Gateways + 1; i <= p.Nodes; i++ {
		existing := make([]int, 0, i-1)
		for id := 1; id < i; id++ {
			existing = append(existing, id)
		}
		k := 1
		if rnd() < 0.6 {
			k = 2
		}
		if k > len(existing) {
			k = len(existing)
		}
		score := make(map[int]float64, len(existing))
		for _, id := range existing {
			score[id] = float64(deg[id]) + rnd()
		}
		sort.Slice(existing, func(a, b int) bool { return score[existing[a]] < score[existing[b]] })
		for j := 0; j < k; j++ {
			addLink(existing[j], i)
		}
	}

	// Добор до средней степени
	targetLinks := int(math.Round(p.Degree * float64(p.Nodes) / 2.0))
	for guard := 0; len(links) < targetLinks && guard < 5000; guard++ {
		low := make([]int, p.Nodes)
		score := make(map[int]float64, p.Nodes)
		for i := 1; i <= p.Nodes; i++ {
			low[i-1] = i
			score[i] = float64(deg[i]) + rnd()
		}
		sort.Slice(low, func(a, b int) bool { return score[low[a]] < score[low[b]] })
		span := 3
		if len(low)-1 < span {
			span = len(low) - 1
		}
		if span > 0 {
			addLink(low[0], low[1+int(rnd()*float64(span))])
		}
	}

	// BFS от шлюзов
	adj := make(map[int][]int, p.Nodes)
	for _, l := range links {
		adj[l.From] = append(adj[l.From], l.To)
		adj[l.To] = append(adj[l.To], l.From)
	}
	depth := make(map[int]int, p.Nodes)
	queue := make([]int, 0, p.Nodes)
	for g := 1; g <= p.Gateways && g <= p.Nodes; g++ {
		depth[g] = 0
		queue = append(queue, g)
	}
	for len(queue) > 0 {
		u := queue[0]
		queue = queue[1:]
		for _, v := range adj[u] {
			if _, ok := depth[v]; !ok {
				depth[v] = depth[u] + 1
				queue = append(queue, v)
			}
		}
	}

	maxDepth := 0
	for _, d := range depth {
		if d > maxDepth {
			maxDepth = d
		}
	}
	edgeCount := int(math.Round(float64(p.Nodes) / 4.0))
	if edgeCount < 3 {
		edgeCount = 3
	}
	nonGw := make([]int, 0, p.Nodes)
	for i := p.Gateways + 1; i <= p.Nodes; i++ {
		nonGw = append(nonGw, i)
	}
	sort.Slice(nonGw, func(a, b int) bool { return depth[nonGw[a]] > depth[nonGw[b]] })
	edgeSet := make(map[int]bool)
	for i := 0; i < edgeCount && i < len(nonGw); i++ {
		edgeSet[nonGw[i]] = true
	}

	for i := range nodes {
		n := &nodes[i]
		if d, ok := depth[n.ID]; ok {
			n.Layer = d
		} else {
			n.Layer = maxDepth
		}
		switch {
		case n.ID <= p.Gateways:
			n.Type = "gateway"
			n.Capacity = 4000
			u := 2500.0
			n.Uplink = &u
		case edgeSet[n.ID]:
			n.Type = "edge"
			n.Capacity = pick([]float64{1000, 2000, 3000})
		default:
			n.Type = "core"
			n.Capacity = pick([]float64{1000, 2000, 3000})
		}
	}

	Layout(nodes)

	degHist := make(map[int]int)
	for _, d := range deg {
		degHist[d]++
	}
	avgDeg := math.Round((2.0*float64(len(links))/float64(p.Nodes))*100) / 100

	return model.NetworkDoc{
		Nodes: nodes,
		Links: links,
		Meta: map[string]any{
			"seed":      seedVal,
			"avgDegree": avgDeg,
			"degHist":   degHist,
		},
	}
}

func Layout(nodes []model.Node) {
	const colW, rowH, maxRows, edgeRowH = 200.0, 100.0, 5, 230.0
	var gws, edges, cores []*model.Node
	for i := range nodes {
		switch nodes[i].Type {
		case "gateway":
			gws = append(gws, &nodes[i])
		case "edge":
			edges = append(edges, &nodes[i])
		default:
			cores = append(cores, &nodes[i])
		}
	}
	sort.Slice(cores, func(a, b int) bool {
		if cores[a].Layer != cores[b].Layer {
			return cores[a].Layer < cores[b].Layer
		}
		return cores[a].ID < cores[b].ID
	})

	columns := [][]*model.Node{gws}
	var cur []*model.Node
	curDepth := -1
	for _, n := range cores {
		if len(cur) >= maxRows || (curDepth != -1 && n.Layer != curDepth && len(cur) >= 3) {
			columns = append(columns, cur)
			cur = nil
		}
		cur = append(cur, n)
		curDepth = n.Layer
	}
	if len(cur) > 0 {
		columns = append(columns, cur)
	}
	columns = append(columns, edges)

	maxH := 0.0
	for i, c := range columns {
		rh := rowH
		if i == len(columns)-1 {
			rh = edgeRowH
		}
		if h := float64(len(c)) * rh; h > maxH {
			maxH = h
		}
	}
	for ci, col := range columns {
		rh := rowH
		if ci == len(columns)-1 {
			rh = edgeRowH
		}
		top := (maxH - float64(len(col))*rh) / 2.0
		for ri, n := range col {
			n.X = 120 + float64(ci)*colW
			n.Y = top + rh*(float64(ri)+0.5)
		}
	}
}
