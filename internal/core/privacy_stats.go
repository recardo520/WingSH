package core

import (
	"time"

	"wingsh/internal/redact"
)

type PrivacyDashboard struct {
	MappingEpoch    uint64                `json:"mapping_epoch"`
	StatsGeneration uint64                `json:"stats_generation"`
	DedupScope      string                `json:"dedup_scope"`
	Window          string                `json:"window"` // "session" | "7d" | "30d"
	ProcessID       string                `json:"process_id"`
	GeneratedAt     time.Time             `json:"generated_at"`
	Timezone        string                `json:"timezone"`        // 本地时区名/偏移说明，用于前端展示自然日口径
	WindowIncludes  string                `json:"window_includes"` // 例如 "含今日，共 7 个本地自然日"
	RetentionDays   int                   `json:"retention_days"`  // 90
	ProtectedHosts  int                   `json:"protected_hosts"`
	ModelBackend    string                `json:"model_backend,omitempty"` // 来自 PrivacyModelStatus().Backend，如 "coreml" / "cpu"，不写死
	ModelState      string                `json:"model_state,omitempty"`
	TotalHits       int64                 `json:"total_hits"`
	RuleHits        int64                 `json:"rule_hits"`
	ModelHits       int64                 `json:"model_hits"`
	JointHits       int64                 `json:"joint_hits"`
	ModelOnlyHits   int64                 `json:"model_only_hits"`
	CustomHits      int64                 `json:"custom_hits"`
	TotalRestored   int64                 `json:"total_restored"`
	TotalBlocked    int64                 `json:"total_blocked"`
	PreviousStatus  string                `json:"previous_status"` // "available" | "no_data" | "not_applicable" (session)
	PreviousHits    int64                 `json:"previous_hits"`   // 仅 previous_status == "available" 时有效（允许为 0）
	Health          PrivacyStatsHealth    `json:"health"`
	Mapper          PrivacyMapperHealth   `json:"mapper"`
	Categories      []PrivacyCategoryStat `json:"categories"`
	Series          []PrivacyTrendPoint   `json:"series"`
	Hosts           []PrivacyHostStat     `json:"hosts"`
	Channels        []PrivacyChannelStat  `json:"channels"`
	GuardEvents     []PrivacyGuardEvent   `json:"guard_events"`    // 最近 50 条持久化边界拒还记录（仅枚举与时间）
	LiveOldestSeq   uint64                `json:"live_oldest_seq"` // 环形缓冲最早可用 seq，前端据此感知覆盖缺口
	LiveLatestSeq   uint64                `json:"live_latest_seq"`
	LiveEvents      []PrivacyAirlockEvent `json:"live_events"` // 最近 20 条纯内存动作元数据
}

type PrivacyStatsHealth struct {
	Incomplete  bool       `json:"incomplete"`
	Status      string     `json:"status"`                  // "ok" | "degraded"
	LastFlushAt *time.Time `json:"last_flush_at,omitempty"` // 最近一次成功落盘时间
	PendingRows int        `json:"pending_rows"`
	Error       string     `json:"error,omitempty"` // degraded 时的可读原因（不含敏感信息）
}

type PrivacyMapperHealth struct {
	Entries  int `json:"entries"`
	Limit    int `json:"limit"`
	Bytes    int `json:"bytes"`
	MaxBytes int `json:"max_bytes"`
}

type PrivacyCategoryStat struct {
	Category      string `json:"category"` // "secret" | "host" | "network" | "pii" | "custom"
	RuleHits      int64  `json:"rule_hits"`
	ModelHits     int64  `json:"model_hits"`
	JointHits     int64  `json:"joint_hits"`
	ModelOnlyHits int64  `json:"model_only_hits"`
	CustomHits    int64  `json:"custom_hits"`
	TotalHits     int64  `json:"total_hits"`
}

type PrivacyTrendPoint struct {
	BucketStart   time.Time `json:"bucket_start"` // 含日期与时区的 RFC3339 时间戳；session 为 30m 桶起点，7d/30d 为本地 00:00:00
	RuleHits      int64     `json:"rule_hits"`
	ModelHits     int64     `json:"model_hits"`
	JointHits     int64     `json:"joint_hits"`
	ModelOnlyHits int64     `json:"model_only_hits"`
	CustomHits    int64     `json:"custom_hits"`
	Restored      int64     `json:"restored"`
	Blocked       int64     `json:"blocked"`
}

type PrivacyHostStat struct {
	HostID   string `json:"host_id"`
	HostName string `json:"host_name"` // Includes deleted hosts
	Deleted  bool   `json:"deleted"`
	Hits     int64  `json:"hits"`
	Restored int64  `json:"restored"`
	Blocked  int64  `json:"blocked"`
}

type PrivacyChannelStat struct {
	Channel string `json:"channel"` // "job_output" | "terminal" | "file_read" | "pulse" | "report" | "metadata"
	Hits    int64  `json:"hits"`
}

type PrivacyGuardEvent struct {
	ID        int64     `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	HostID    string    `json:"host_id"`
	HostName  string    `json:"host_name"`
	Reason    string    `json:"reason"`  // DenyReason 枚举
	Channel   string    `json:"channel"` // "job_start" | "terminal_write" | "file_write"
}

type PrivacyAirlockEvent struct {
	Seq       uint64    `json:"seq"`
	At        time.Time `json:"at"`
	HostID    string    `json:"host_id"`
	HostName  string    `json:"host_name"`
	Direction string    `json:"direction"` // "out" | "in" | "reject"
	Category  string    `json:"category,omitempty"`
	Engine    string    `json:"engine"` // "rule" | "model" | "custom" | "mapper" | "guard"
	Channel   string    `json:"channel"`
	Count     int       `json:"count"`
	Reason    string    `json:"reason,omitempty"` // 仅 direction == "reject"
}

type PrivacyMappingQuery struct {
	Alias    string `json:"alias,omitempty"`
	HostID   string `json:"host_id,omitempty"`  // 可选按主机过滤
	Category string `json:"category,omitempty"` // 可选按类别过滤
	Offset   int    `json:"offset"`
	Limit    int    `json:"limit"` // 默认 50，上限 100
}

type PrivacyMappingPage struct {
	MappingEpoch    uint64                `json:"mapping_epoch"`
	StatsGeneration uint64                `json:"stats_generation"`
	Pagination      string                `json:"pagination"`
	ProcessID       string                `json:"process_id"`
	Total           int                   `json:"total"`
	HasMore         bool                  `json:"has_more"`
	Items           []PrivacyMappingEntry `json:"items"`
}

type PrivacyMappingEntry struct {
	RuleID         string                 `json:"rule_id,omitempty"`
	Score          float32                `json:"score,omitempty"`
	Context        *redact.MappingContext `json:"context,omitempty"`
	HostsTruncated bool                   `json:"hosts_truncated"`
	Alias          string                 `json:"alias"`         // sx-...
	Category       string                 `json:"category"`      // "secret" | "host" | "network" | "pii" | "custom"
	OriginEngine   string                 `json:"origin_engine"` // 首次发现该实体的引擎: "rule" | "model" | "custom"
	HitCount       int64                  `json:"hit_count"`     // 本次进程替换次数
	RestoreCount   int64                  `json:"restore_count"` // 本次进程安全还原次数
	Restricted     bool                   `json:"restricted"`    // true = 仅限来源主机使用
	HostIDs        []string               `json:"host_ids,omitempty"`
	Hosts          []string               `json:"hosts"` // 关联主机展示名（含已删除主机）
	LastSeenAt     time.Time              `json:"last_seen_at"`
}

type PrivacyMappingReveal struct {
	ProcessID       string `json:"process_id"`
	MappingEpoch    uint64 `json:"mapping_epoch"`
	StatsGeneration uint64 `json:"stats_generation"`
	Alias           string `json:"alias"`
	Value           string `json:"value"`     // 仅按需单条返回，前端默认折叠且限时自动收起
	Length          int    `json:"length"`    // 原始字节长度
	Truncated       bool   `json:"truncated"` // 超过 4 KiB 时截断展示保护 UI
}
