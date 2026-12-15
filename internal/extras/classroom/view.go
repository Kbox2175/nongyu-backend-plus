package classroom

// 响应体（对外 JSON 形状）。
//
// 从 handler.go 拆出：这些 struct 是**协议契约**，不是 handler 逻辑。

type buildingView struct {
	ID          int64    `json:"id"`
	Key         string   `json:"key"`
	No          string   `json:"no"`
	Zone        string   `json:"zone,omitempty"`
	DisplayName string   `json:"displayName"`
	Aliases     []string `json:"aliases,omitempty"`
	Campus      string   `json:"campus,omitempty"`
	Lat         *float64 `json:"lat,omitempty"`
	Lng         *float64 `json:"lng,omitempty"`
	// MapPx/MapPy 是底图像素坐标（原点左上，px 向右、py 向下）。
	// 维护者口径「给用户的是两个都要」：经纬度与像素同时下发。
	MapPx       *float64    `json:"mapPx,omitempty"`
	MapPy       *float64    `json:"mapPy,omitempty"`
	AddressText string      `json:"addressText,omitempty"`
	Note        string      `json:"note,omitempty"`
	Enabled     bool        `json:"enabled"`
	Routes      []routeView `json:"routes,omitempty"`
}

type routeView struct {
	ID          int64       `json:"id"`
	Title       string      `json:"title"`
	Description string      `json:"description,omitempty"`
	StartLabel  string      `json:"startLabel,omitempty"`
	Recommended bool        `json:"recommended"`
	SortOrder   int         `json:"sortOrder"`
	Enabled     bool        `json:"enabled"`
	Points      []pointView `json:"points"`
}

type pointView struct {
	Seq int     `json:"seq"`
	Lat float64 `json:"lat"`
	Lng float64 `json:"lng"`
	// 与 buildingView 同理：像素与经纬度同时下发。
	MapPx *float64 `json:"mapPx,omitempty"`
	MapPy *float64 `json:"mapPy,omitempty"`
	Label string   `json:"label,omitempty"`
}

func toBuildingView(b *Building) buildingView {
	v := buildingView{
		ID: b.ID, Key: b.Key, No: b.No, Zone: b.Zone,
		DisplayName: b.DisplayName, Aliases: b.Aliases, Campus: b.Campus,
		Lat: b.Lat, Lng: b.Lng, MapPx: b.MapPx, MapPy: b.MapPy,
		AddressText: b.AddressText, Note: b.Note,
		Enabled: b.Enabled,
	}
	if len(b.Routes) > 0 {
		v.Routes = make([]routeView, 0, len(b.Routes))
		for _, rt := range b.Routes {
			v.Routes = append(v.Routes, toRouteView(rt))
		}
	}
	return v
}

func toRouteView(r *Route) routeView {
	v := routeView{
		ID: r.ID, Title: r.Title, Description: r.Description,
		StartLabel: r.StartLabel, Recommended: r.Recommended,
		SortOrder: r.SortOrder, Enabled: r.Enabled,
		Points: make([]pointView, 0, len(r.Points)),
	}
	for _, p := range r.Points {
		v.Points = append(v.Points, pointView{
			Seq: p.Seq, Lat: p.Lat, Lng: p.Lng,
			MapPx: p.MapPx, MapPy: p.MapPy, Label: p.Label,
		})
	}
	return v
}
