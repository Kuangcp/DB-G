package engine

// Capabilities 是数据源能力位；UI 按位降级功能。
type Capabilities uint32

const (
	CapEditableResult Capabilities = 1 << iota
	CapFetchMore
	CapObjectDDL
	CapSQLCompletion
	CapObjects
	CapColumns
	CapExplain
	CapExplainAnalyze
	CapObjectStats
	CapForeignKeys
	CapIndexes
	CapKeys
	CapKeyEdit
	CapResources
	CapRecords
	CapHealth
)

type capabilityInfo struct {
	bit  Capabilities
	name string
}

// capabilityInfos 是能力位的稳定名称；新增位必须同时在这里登记（capabilities_test 会守住）。
var capabilityInfos = []capabilityInfo{
	{CapEditableResult, "editable-result"},
	{CapFetchMore, "fetch-more"},
	{CapObjectDDL, "object-ddl"},
	{CapSQLCompletion, "sql-completion"},
	{CapObjects, "objects"},
	{CapColumns, "columns"},
	{CapExplain, "explain"},
	{CapExplainAnalyze, "explain-analyze"},
	{CapObjectStats, "object-stats"},
	{CapForeignKeys, "foreign-keys"},
	{CapIndexes, "indexes"},
	{CapKeys, "keys"},
	{CapKeyEdit, "key-edit"},
	{CapResources, "resources"},
	{CapRecords, "records"},
	{CapHealth, "health"},
}

func (c Capabilities) Has(x Capabilities) bool { return c&x != 0 }

// CapabilityByName 把稳定名称解析成能力位；插件 manifest 用它声明能力。
func CapabilityByName(name string) (Capabilities, bool) {
	for _, info := range capabilityInfos {
		if info.name == name {
			return info.bit, true
		}
	}
	return 0, false
}
