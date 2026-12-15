package classroom

// 请求体（入站 JSON 形状）与请求→输入映射。
//
// 从 handler.go 拆出：请求体是传输层契约，不是 handler 逻辑。

type buildingRequest struct {
	BuildingNo  string   `json:"buildingNo"`
	Zone        string   `json:"zone"`
	DisplayName string   `json:"displayName"`
	Aliases     []string `json:"aliases"`
	Campus      string   `json:"campus"`
	Lat         *float64 `json:"lat"`
	Lng         *float64 `json:"lng"`
	// MapPx/MapPy 必填（维护者：不兼容旧数据，强制传像素）。
	// 后端按 campus 底图的换算参数派生 lat/lng，传入的 lat/lng 会被覆盖。
	MapPx       *float64 `json:"mapPx"`
	MapPy       *float64 `json:"mapPy"`
	AddressText string   `json:"addressText"`
	Note        string   `json:"note"`
	Enabled     *bool    `json:"enabled"`
}

func (in buildingRequest) toInput() BuildingInput {
	return BuildingInput{
		BuildingNo: in.BuildingNo, Zone: in.Zone, DisplayName: in.DisplayName,
		Aliases: in.Aliases, Campus: in.Campus, Lat: in.Lat, Lng: in.Lng,
		MapPx: in.MapPx, MapPy: in.MapPy,
		AddressText: in.AddressText, Note: in.Note, Enabled: in.Enabled,
	}
}
