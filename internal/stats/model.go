package stats

const (
	// APIRandom 标识随机图片接口统计类型。
	APIRandom = "random"
	// APIToday 标识每日图片接口统计类型。
	APIToday = "today"
)

// FileData 持久化到 data/stats.json 的调用统计数据结构。
type FileData struct {
	Total     int64                  `json:"total"`
	UpdatedAt string                 `json:"updated_at,omitempty"`
	Daily     map[string]*DailyStats `json:"daily"`
}

// DailyStats 单日接口调用明细统计。
type DailyStats struct {
	Total  int64            `json:"total"`
	Random int64            `json:"random"`
	Today  int64            `json:"today"`
	Groups map[string]int64 `json:"groups,omitempty"`
}

// DayPoint 趋势图使用的单日汇总点。
type DayPoint struct {
	Date   string `json:"date"`
	Total  int64  `json:"total"`
	Random int64  `json:"random"`
	Today  int64  `json:"today"`
}

// Summary 供首页与统计接口返回的实时统计汇总。
type Summary struct {
	Today         int64            `json:"today"`
	TodayRandom   int64            `json:"today_random"`
	TodayToday    int64            `json:"today_today"`
	Last7Days     int64            `json:"last_7_days"`
	Last30Days    int64            `json:"last_30_days"`
	Total         int64            `json:"total"`
	Trend7Days    []DayPoint       `json:"trend_7d"`
	Trend30Days   []DayPoint       `json:"trend_30d"`
	TodayByGroup  map[string]int64 `json:"today_by_group"`
	Last30ByGroup map[string]int64 `json:"last_30d_by_group"`
}
