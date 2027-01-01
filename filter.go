package osdk

import "encoding/json"

// FilterExpr is an immutable LoamBase Ontology filter AST node.
// It represents either a leaf condition (propertyApiName + operator + optional value)
// or a composite logic group (AND / OR / NOT with nested conditions).
type FilterExpr struct {
	propertyAPIName string
	operator        string
	value           any
	hasValue        bool

	logicOperator string
	conditions    []FilterExpr
}

// IsZero reports whether the filter expression is empty.
func (f FilterExpr) IsZero() bool {
	return f.logicOperator == "" && f.propertyAPIName == "" && f.operator == ""
}

// IsGroup reports whether the filter expression is a composite AND/OR/NOT group.
func (f FilterExpr) IsGroup() bool {
	return f.logicOperator != ""
}

// Eq matches records where field equals value (operator: EQUALS).
func Eq(field string, value any) FilterExpr {
	return FilterExpr{propertyAPIName: field, operator: "EQUALS", value: value, hasValue: true}
}

// Ne matches records where field does not equal value (operator: NOT_EQUALS).
func Ne(field string, value any) FilterExpr {
	return FilterExpr{propertyAPIName: field, operator: "NOT_EQUALS", value: value, hasValue: true}
}

// Gt matches records where field is strictly greater than value (operator: GREATER_THAN).
func Gt(field string, value any) FilterExpr {
	return FilterExpr{propertyAPIName: field, operator: "GREATER_THAN", value: value, hasValue: true}
}

// Gte matches records where field is greater than or equal to value (operator: GREATER_OR_EQUALS).
func Gte(field string, value any) FilterExpr {
	return FilterExpr{propertyAPIName: field, operator: "GREATER_OR_EQUALS", value: value, hasValue: true}
}

// Lt matches records where field is strictly less than value (operator: LESS_THAN).
func Lt(field string, value any) FilterExpr {
	return FilterExpr{propertyAPIName: field, operator: "LESS_THAN", value: value, hasValue: true}
}

// Lte matches records where field is less than or equal to value (operator: LESS_OR_EQUALS).
func Lte(field string, value any) FilterExpr {
	return FilterExpr{propertyAPIName: field, operator: "LESS_OR_EQUALS", value: value, hasValue: true}
}

// In matches records where field is contained in values (operator: IN).
func In(field string, values any) FilterExpr {
	return FilterExpr{propertyAPIName: field, operator: "IN", value: values, hasValue: true}
}

// Nin matches records where field is not contained in values (operator: NOT_IN).
func Nin(field string, values any) FilterExpr {
	return FilterExpr{propertyAPIName: field, operator: "NOT_IN", value: values, hasValue: true}
}

// Contains matches records where field contains substring value (operator: CONTAINS).
func Contains(field string, value string) FilterExpr {
	return FilterExpr{propertyAPIName: field, operator: "CONTAINS", value: value, hasValue: true}
}

// StartsWith matches records where field starts with prefix value (operator: STARTS_WITH).
func StartsWith(field string, value string) FilterExpr {
	return FilterExpr{propertyAPIName: field, operator: "STARTS_WITH", value: value, hasValue: true}
}

// EndsWith matches records where field ends with suffix value (operator: ENDS_WITH).
func EndsWith(field string, value string) FilterExpr {
	return FilterExpr{propertyAPIName: field, operator: "ENDS_WITH", value: value, hasValue: true}
}

// IsNull matches records where field is null (operator: IS_NULL).
func IsNull(field string) FilterExpr {
	return FilterExpr{propertyAPIName: field, operator: "IS_NULL"}
}

// IsNotNull matches records where field is non-null (operator: IS_NOT_NULL).
func IsNotNull(field string) FilterExpr {
	return FilterExpr{propertyAPIName: field, operator: "IS_NOT_NULL"}
}

// Like matches records where field matches a SQL LIKE pattern (operator: LIKE).
func Like(field, pattern string) FilterExpr {
	return FilterExpr{propertyAPIName: field, operator: "LIKE", value: pattern, hasValue: true}
}

// ILike matches records where field matches a SQL LIKE pattern case-insensitively (operator: ILIKE).
func ILike(field, pattern string) FilterExpr {
	return FilterExpr{propertyAPIName: field, operator: "ILIKE", value: pattern, hasValue: true}
}

// IsEmpty matches records where string field is null or empty (operator: IS_EMPTY).
func IsEmpty(field string) FilterExpr {
	return FilterExpr{propertyAPIName: field, operator: "IS_EMPTY"}
}

// IsNotEmpty matches records where string field is non-null and non-empty (operator: IS_NOT_EMPTY).
func IsNotEmpty(field string) FilterExpr {
	return FilterExpr{propertyAPIName: field, operator: "IS_NOT_EMPTY"}
}

// GeoWithinDistance matches GEOPOINT/GEOSHAPE records within radiusMeters of (centerLat, centerLon) (operator: GEO_WITHIN_DISTANCE).
func GeoWithinDistance(field string, centerLat, centerLon, radiusMeters float64) FilterExpr {
	return FilterExpr{
		propertyAPIName: field,
		operator:        "GEO_WITHIN_DISTANCE",
		value: map[string]any{
			"centerLat":    centerLat,
			"centerLon":    centerLon,
			"radiusMeters": radiusMeters,
		},
		hasValue: true,
	}
}

// GeoBbox matches GEOPOINT/GEOSHAPE records inside bounding box [minLon, minLat, maxLon, maxLat] (operator: GEO_BBOX).
func GeoBbox(field string, minLon, minLat, maxLon, maxLat float64) FilterExpr {
	return FilterExpr{
		propertyAPIName: field,
		operator:        "GEO_BBOX",
		value:           []float64{minLon, minLat, maxLon, maxLat},
		hasValue:        true,
	}
}

// GeoContainsPoint matches GEOSHAPE records containing the point (pointLat, pointLon) (operator: GEO_CONTAINS_POINT).
func GeoContainsPoint(field string, pointLat, pointLon float64) FilterExpr {
	return FilterExpr{
		propertyAPIName: field,
		operator:        "GEO_CONTAINS_POINT",
		value: map[string]any{
			"pointLat": pointLat,
			"pointLon": pointLon,
		},
		hasValue: true,
	}
}

// GeoIntersects matches GEOPOINT/GEOSHAPE records intersecting the given GeoJSON geometry (operator: GEO_INTERSECTS).
func GeoIntersects(field string, geometry any) FilterExpr {
	return FilterExpr{
		propertyAPIName: field,
		operator:        "GEO_INTERSECTS",
		value:           geometry,
		hasValue:        true,
	}
}

// TsWindow specifies an optional time window for TimeSeries pre-filter operators.
type TsWindow struct {
	StartTime string `json:"startTime,omitempty"`
	EndTime   string `json:"endTime,omitempty"`
	Last      string `json:"last,omitempty"`
}

// TsAggCompare matches TIME_SERIES records whose window aggregate satisfies op threshold (operator: TS_AGG_COMPARE).
func TsAggCompare(field, agg, op string, threshold float64, window *TsWindow) FilterExpr {
	val := map[string]any{
		"agg":       agg,
		"op":        op,
		"threshold": threshold,
	}
	if window != nil {
		val["window"] = window
	}
	return FilterExpr{propertyAPIName: field, operator: "TS_AGG_COMPARE", value: val, hasValue: true}
}

// TsLatestEq matches TIME_SERIES records whose latest point equals value (operator: TS_LATEST_EQ).
func TsLatestEq(field string, value any, window *TsWindow) FilterExpr {
	val := map[string]any{
		"value": value,
	}
	if window != nil {
		val["window"] = window
	}
	return FilterExpr{propertyAPIName: field, operator: "TS_LATEST_EQ", value: val, hasValue: true}
}

// TsAnyMatch matches TIME_SERIES records containing any of values within the window (operator: TS_ANY_MATCH).
func TsAnyMatch(field string, values any, window *TsWindow) FilterExpr {
	val := map[string]any{
		"values": values,
	}
	if window != nil {
		val["window"] = window
	}
	return FilterExpr{propertyAPIName: field, operator: "TS_ANY_MATCH", value: val, hasValue: true}
}

// TsMatchCount matches TIME_SERIES records with at least minCount points matching values (operator: TS_MATCH_COUNT).
func TsMatchCount(field string, values any, minCount int, window *TsWindow) FilterExpr {
	val := map[string]any{
		"values":   values,
		"minCount": minCount,
	}
	if window != nil {
		val["window"] = window
	}
	return FilterExpr{propertyAPIName: field, operator: "TS_MATCH_COUNT", value: val, hasValue: true}
}

// TsHasData matches TIME_SERIES records that have at least one data point (operator: TS_HAS_DATA).
func TsHasData(field string, window *TsWindow) FilterExpr {
	if window == nil {
		return FilterExpr{propertyAPIName: field, operator: "TS_HAS_DATA"}
	}
	return FilterExpr{
		propertyAPIName: field,
		operator:        "TS_HAS_DATA",
		value:           map[string]any{"window": window},
		hasValue:        true,
	}
}

// TsNoData matches TIME_SERIES records that have no data points (operator: TS_NO_DATA).
func TsNoData(field string, window *TsWindow) FilterExpr {
	if window == nil {
		return FilterExpr{propertyAPIName: field, operator: "TS_NO_DATA"}
	}
	return FilterExpr{
		propertyAPIName: field,
		operator:        "TS_NO_DATA",
		value:           map[string]any{"window": window},
		hasValue:        true,
	}
}

func makeGroup(logic string, exprs ...FilterExpr) FilterExpr {
	cleaned := make([]FilterExpr, 0, len(exprs))
	for _, e := range exprs {
		if !e.IsZero() {
			cleaned = append(cleaned, e)
		}
	}
	return FilterExpr{
		logicOperator: logic,
		conditions:    cleaned,
	}
}

// And combines multiple filter expressions with logical AND.
func And(exprs ...FilterExpr) FilterExpr {
	return makeGroup("AND", exprs...)
}

// Or combines multiple filter expressions with logical OR.
func Or(exprs ...FilterExpr) FilterExpr {
	return makeGroup("OR", exprs...)
}

// Not negates one or more filter expressions with logical NOT.
func Not(exprs ...FilterExpr) FilterExpr {
	return makeGroup("NOT", exprs...)
}

// ToWire converts the filter expression to the LoamBase backend JSON map representation.
func (f FilterExpr) ToWire() map[string]any {
	if f.IsZero() {
		return nil
	}
	if f.IsGroup() {
		conds := make([]map[string]any, 0, len(f.conditions))
		for _, c := range f.conditions {
			if w := c.ToWire(); w != nil {
				conds = append(conds, w)
			}
		}
		return map[string]any{
			"logicOperator": f.logicOperator,
			"conditions":    conds,
		}
	}
	m := map[string]any{
		"propertyApiName": f.propertyAPIName,
		"operator":        f.operator,
	}
	if f.hasValue {
		m["value"] = f.value
	}
	return m
}

// MarshalJSON serializes FilterExpr directly into the LoamBase backend wire format.
func (f FilterExpr) MarshalJSON() ([]byte, error) {
	if f.IsZero() {
		return []byte("null"), nil
	}
	if f.IsGroup() {
		type wireGroup struct {
			LogicOperator string       `json:"logicOperator"`
			Conditions    []FilterExpr `json:"conditions"`
		}
		conds := f.conditions
		if conds == nil {
			conds = []FilterExpr{}
		}
		return json.Marshal(wireGroup{
			LogicOperator: f.logicOperator,
			Conditions:    conds,
		})
	}
	if f.hasValue {
		type wireLeafWithValue struct {
			PropertyAPIName string `json:"propertyApiName"`
			Operator        string `json:"operator"`
			Value           any    `json:"value"`
		}
		return json.Marshal(wireLeafWithValue{
			PropertyAPIName: f.propertyAPIName,
			Operator:        f.operator,
			Value:           f.value,
		})
	}
	type wireLeafNoValue struct {
		PropertyAPIName string `json:"propertyApiName"`
		Operator        string `json:"operator"`
	}
	return json.Marshal(wireLeafNoValue{
		PropertyAPIName: f.propertyAPIName,
		Operator:        f.operator,
	})
}

// buildFilterWire normalizes a list of FilterExpr into a single top-level FilterSpec group.
func buildFilterWire(filters []FilterExpr) *FilterExpr {
	cleaned := make([]FilterExpr, 0, len(filters))
	for _, f := range filters {
		if !f.IsZero() {
			cleaned = append(cleaned, f)
		}
	}
	if len(cleaned) == 0 {
		return nil
	}
	if len(cleaned) == 1 && cleaned[0].IsGroup() {
		g := cleaned[0]
		return &g
	}
	g := And(cleaned...)
	return &g
}

// flattenLeafFilterDTOs flattens a FilterExpr slice into dashboard metric FilterSpecDto items.
func flattenLeafFilterDTOs(filters []FilterExpr) []map[string]any {
	var out []map[string]any
	var walk func(FilterExpr)
	walk = func(f FilterExpr) {
		if f.IsZero() {
			return
		}
		if f.IsGroup() {
			for _, child := range f.conditions {
				walk(child)
			}
			return
		}
		item := map[string]any{
			"field":    f.propertyAPIName,
			"operator": f.operator,
		}
		if f.hasValue {
			item["value"] = f.value
		}
		out = append(out, item)
	}
	for _, f := range filters {
		walk(f)
	}
	return out
}
