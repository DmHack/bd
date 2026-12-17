package model

type Node struct {
	ID       int      `json:"id"`
	Type     string   `json:"type"`
	Capacity float64  `json:"capacity"`
	Uplink   *float64 `json:"uplink,omitempty"`
	Layer    int      `json:"layer,omitempty"`
	X        float64  `json:"x"`
	Y        float64  `json:"y"`
}

type Link struct {
	ID       int     `json:"id"`
	From     int     `json:"from"`
	To       int     `json:"to"`
	Capacity float64 `json:"capacity"`
}

type Subscriber struct {
	ID         int      `json:"id"`
	CustID     int      `json:"cust_id"`
	Node       int      `json:"node"`
	Guaranteed float64  `json:"guaranteed"`
	Requested  *float64 `json:"requested,omitempty"`
	Weight     float64  `json:"weight"`
	CName      string   `json:"cname,omitempty"`
	Tariff     string   `json:"tariff,omitempty"`
	Origin     string   `json:"origin,omitempty"`
}

type NetworkDoc struct {
	Nodes       []Node         `json:"nodes"`
	Links       []Link         `json:"links"`
	Subscribers []Subscriber   `json:"subscribers"`
	Meta        map[string]any `json:"meta"`
}

type LinkFlow struct {
	Forward  float64 `json:"forward"`
	Backward float64 `json:"backward"`
	Load     float64 `json:"load"`
}

type EstimateResult struct {
	Status           string           `json:"status"`
	Message          string           `json:"message,omitempty"`
	Mode             string           `json:"mode"`
	DemandCap        bool             `json:"demandCap"`
	NSubscribers     int              `json:"nSubscribers"`
	NLinks           int              `json:"nLinks"`
	Optimistic       *float64         `json:"optimistic,omitempty"`
	Bottleneck       *int             `json:"bottleneck,omitempty"`
	OptimisticPerSub map[int]*float64 `json:"optimisticPerSub,omitempty"`
	Realistic        *float64         `json:"realistic,omitempty"`
	SubFlows         map[int]float64  `json:"subFlows,omitempty"`
	LinkFlows        map[int]LinkFlow `json:"linkFlows,omitempty"`
	NodeLoad         map[int]float64  `json:"nodeLoad,omitempty"`
	TotalFlow        *float64         `json:"totalFlow,omitempty"`
	ElapsedMs        int64            `json:"elapsedMs"`
}
