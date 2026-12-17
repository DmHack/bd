package solver

import (
	"fmt"
	"math"
	"sort"
	"sync"
	"time"

	"gonum.org/v1/gonum/mat"
	"gonum.org/v1/gonum/optimize/convex/lp"

	"netcap-mac/internal/model"
)

const eps = 1e-7

type constraint struct {
	coefs map[string]float64
	op    string // "<=", ">=", "="
	rhs   float64
}

type lpProblem struct {
	varIndex map[string]int
	varNames []string
	rows     []constraint
}

func newLP() *lpProblem {
	return &lpProblem{varIndex: make(map[string]int)}
}

func (p *lpProblem) addVar(name string) int {
	if idx, ok := p.varIndex[name]; ok {
		return idx
	}
	idx := len(p.varNames)
	p.varIndex[name] = idx
	p.varNames = append(p.varNames, name)
	return idx
}

func (p *lpProblem) addRow(coefs map[string]float64, op string, rhs float64) {
	for k := range coefs {
		p.addVar(k)
	}
	p.rows = append(p.rows, constraint{coefs: coefs, op: op, rhs: rhs})
}

func (p *lpProblem) clone() *lpProblem {
	cp := &lpProblem{
		varIndex: make(map[string]int, len(p.varIndex)),
		varNames: append([]string(nil), p.varNames...),
		rows:     make([]constraint, len(p.rows)),
	}
	for k, v := range p.varIndex {
		cp.varIndex[k] = v
	}
	for i, r := range p.rows {
		m := make(map[string]float64, len(r.coefs))
		for k, v := range r.coefs {
			m[k] = v
		}
		cp.rows[i] = constraint{coefs: m, op: r.op, rhs: r.rhs}
	}
	return cp
}

// solveMax решает задачу max (obj^T x) при x >= 0 через gonum lp.Simplex.
func (p *lpProblem) solveMax(obj map[string]float64) (float64, map[string]float64, bool) {
	nOrig := len(p.varNames)
	nSlack := 0
	for _, r := range p.rows {
		if r.op == "<=" || r.op == ">=" {
			nSlack++
		}
	}
	nCols := nOrig + nSlack
	nRows := len(p.rows)

	A := mat.NewDense(nRows, nCols, nil)
	b := make([]float64, nRows)
	c := make([]float64, nCols)

	for name, w := range obj {
		if idx, ok := p.varIndex[name]; ok {
			c[idx] = -w // Simplex минимизирует c^T x
		}
	}

	slackCol := nOrig
	for i, r := range p.rows {
		sign := 1.0
		rhs := r.rhs
		if rhs < 0 {
			sign = -1.0
			rhs = -rhs
		}
		b[i] = rhs
		for name, val := range r.coefs {
			A.Set(i, p.varIndex[name], sign*val)
		}
		switch r.op {
		case "<=":
			A.Set(i, slackCol, sign*1.0)
			slackCol++
		case ">=":
			A.Set(i, slackCol, sign*-1.0)
			slackCol++
		}
	}

	opt, x, err := lp.Simplex(c, A, b, 0, nil)
	if err != nil {
		return 0, nil, false
	}
	sol := make(map[string]float64, nOrig)
	for i, name := range p.varNames {
		sol[name] = x[i]
	}
	return -opt, sol, true
}

func buildBase(net model.NetworkDoc, demandCap bool) *lpProblem {
	p := newLP()
	inflow := make(map[int][]string)
	outflow := make(map[int][]string)

	for _, l := range net.Links {
		fwd := fmt.Sprintf("f_%d_%d_%d", l.ID, l.From, l.To)
		bwd := fmt.Sprintf("f_%d_%d_%d", l.ID, l.To, l.From)
		p.addRow(map[string]float64{fwd: 1, bwd: 1}, "<=", l.Capacity)
		outflow[l.From] = append(outflow[l.From], fwd)
		inflow[l.To] = append(inflow[l.To], fwd)
		outflow[l.To] = append(outflow[l.To], bwd)
		inflow[l.From] = append(inflow[l.From], bwd)
	}

	for _, n := range net.Nodes {
		if n.Type == "gateway" {
			v := fmt.Sprintf("in_%d", n.ID)
			capVal := n.Capacity
			if n.Uplink != nil {
				capVal = *n.Uplink
			}
			p.addRow(map[string]float64{v: 1}, "<=", capVal)
			inflow[n.ID] = append(inflow[n.ID], v)
		}
	}

	for _, s := range net.Subscribers {
		v := fmt.Sprintf("sub_%d", s.ID)
		p.addVar(v)
		if s.Guaranteed > 0 {
			p.addRow(map[string]float64{v: 1}, ">=", s.Guaranteed)
		}
		if demandCap && s.Requested != nil {
			p.addRow(map[string]float64{v: 1}, "<=", *s.Requested)
		}
		outflow[s.Node] = append(outflow[s.Node], v)
	}

	for _, n := range net.Nodes {
		bal := make(map[string]float64)
		capRow := make(map[string]float64)
		for _, v := range inflow[n.ID] {
			bal[v] += 1
			capRow[v] += 1
		}
		for _, v := range outflow[n.ID] {
			bal[v] -= 1
		}
		if len(bal) > 0 {
			p.addRow(bal, "=", 0)
		}
		if len(capRow) > 0 {
			p.addRow(capRow, "<=", n.Capacity)
		}
	}
	return p
}

func round4(v float64) float64 { return math.Round(v*10000) / 10000 }

func Estimate(net model.NetworkDoc, mode string, demandCap bool) model.EstimateResult {
	t0 := time.Now()
	if mode == "" {
		mode = "equal"
	}
	out := model.EstimateResult{
		Status:       "ok",
		Mode:         mode,
		DemandCap:    demandCap,
		NSubscribers: len(net.Subscribers),
		NLinks:       len(net.Links),
	}
	if len(net.Subscribers) == 0 {
		out.Status = "no_subscribers"
		return out
	}

	base := buildBase(net, demandCap)

	// 1. Проверка допустимости
	if _, _, ok := base.solveMax(nil); !ok {
		out.Status = "infeasible"
		out.Message = "Договорные минимумы невыполнимы при заданных мощностях"
		out.ElapsedMs = time.Since(t0).Milliseconds()
		return out
	}

	// 2. Оптимистическая оценка (параллельно по абонентам)
	perSub := make(map[int]*float64, len(net.Subscribers))
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, s := range net.Subscribers {
		s := s
		wg.Add(1)
		go func() {
			defer wg.Done()
			opt, _, ok := base.solveMax(map[string]float64{fmt.Sprintf("sub_%d", s.ID): 1})
			mu.Lock()
			if ok {
				v := round4(opt)
				perSub[s.ID] = &v
			} else {
				perSub[s.ID] = nil
			}
			mu.Unlock()
		}()
	}
	wg.Wait()

	type pair struct {
		id  int
		val float64
	}
	var vals []pair
	for id, v := range perSub {
		if v != nil {
			vals = append(vals, pair{id, *v})
		}
	}
	sort.Slice(vals, func(a, b int) bool { return vals[a].val < vals[b].val })
	if len(vals) > 0 {
		opt := vals[0].val
		bn := vals[0].id
		out.Optimistic = &opt
		out.Bottleneck = &bn
	}
	out.OptimisticPerSub = perSub

	// 3. Реалистическая оценка: max v, x_ab >= v * w_ab
	weights := make(map[int]float64, len(net.Subscribers))
	for _, s := range net.Subscribers {
		if mode == "weighted" && s.Weight > 0 {
			weights[s.ID] = s.Weight
		} else {
			weights[s.ID] = 1
		}
	}

	m2 := base.clone()
	m2.addVar("v")
	for _, s := range net.Subscribers {
		m2.addRow(map[string]float64{
			"v":                         weights[s.ID],
			fmt.Sprintf("sub_%d", s.ID): -1,
		}, "<=", 0)
	}
	optV, sol2, ok2 := m2.solveMax(map[string]float64{"v": 1})
	if ok2 {
		rv := round4(optV)
		out.Realistic = &rv

		// 4. Максимизация суммарного потока при x_ab >= v * w_ab
		m3 := base.clone()
		obj3 := make(map[string]float64, len(net.Subscribers))
		for _, s := range net.Subscribers {
			vName := fmt.Sprintf("sub_%d", s.ID)
			minVal := rv*weights[s.ID] - eps
			if minVal > 0 {
				m3.addRow(map[string]float64{vName: 1}, ">=", minVal)
			}
			obj3[vName] = 1
		}
		_, sol3, ok3 := m3.solveMax(obj3)
		sol := sol2
		if ok3 {
			sol = sol3
		}

		out.SubFlows = make(map[int]float64, len(net.Subscribers))
		total := 0.0
		for _, s := range net.Subscribers {
			v := round4(sol[fmt.Sprintf("sub_%d", s.ID)])
			out.SubFlows[s.ID] = v
			total += v
		}
		tf := round4(total)
		out.TotalFlow = &tf

		out.LinkFlows = make(map[int]model.LinkFlow, len(net.Links))
		for _, l := range net.Links {
			f := sol[fmt.Sprintf("f_%d_%d_%d", l.ID, l.From, l.To)]
			b := sol[fmt.Sprintf("f_%d_%d_%d", l.ID, l.To, l.From)]
			out.LinkFlows[l.ID] = model.LinkFlow{
				Forward:  round4(f),
				Backward: round4(b),
				Load:     round4(f + b),
			}
		}

		out.NodeLoad = make(map[int]float64, len(net.Nodes))
		for _, n := range net.Nodes {
			load := 0.0
			if n.Type == "gateway" {
				load += sol[fmt.Sprintf("in_%d", n.ID)]
			}
			for _, l := range net.Links {
				if l.To == n.ID {
					load += sol[fmt.Sprintf("f_%d_%d_%d", l.ID, l.From, l.To)]
				}
				if l.From == n.ID {
					load += sol[fmt.Sprintf("f_%d_%d_%d", l.ID, l.To, l.From)]
				}
			}
			out.NodeLoad[n.ID] = round4(load)
		}
	}

	out.ElapsedMs = time.Since(t0).Milliseconds()
	return out
}
