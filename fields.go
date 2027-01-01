package osdk

import (
	"encoding/json"
	"fmt"
)

// NumberConstraint restricts NumberField to Go signed integer and floating-point numeric types.
type NumberConstraint interface {
	~int | ~int32 | ~int64 | ~float32 | ~float64
}

// StringField is a strongly-typed ontology STRING / RICH_TEXT property descriptor.
type StringField string

// NewStringField creates a StringField for the given property API name.
func NewStringField(name string) StringField { return StringField(name) }

// Name returns the property API name.
func (f StringField) Name() string { return string(f) }

// Eq matches records where the property equals v.
func (f StringField) Eq(v string) FilterExpr { return Eq(string(f), v) }

// Ne matches records where the property does not equal v.
func (f StringField) Ne(v string) FilterExpr { return Ne(string(f), v) }

// In matches records where the property is one of values.
func (f StringField) In(values ...string) FilterExpr {
	if values == nil {
		values = []string{}
	}
	return In(string(f), values)
}

// NotIn matches records where the property is not one of values.
func (f StringField) NotIn(values ...string) FilterExpr {
	if values == nil {
		values = []string{}
	}
	return Nin(string(f), values)
}

// Contains matches records where the property contains substring v.
func (f StringField) Contains(v string) FilterExpr { return Contains(string(f), v) }

// Like matches records where the property matches SQL LIKE pattern.
func (f StringField) Like(pattern string) FilterExpr { return Like(string(f), pattern) }

// ILike matches records where the property matches SQL LIKE pattern case-insensitively.
func (f StringField) ILike(pattern string) FilterExpr { return ILike(string(f), pattern) }

// StartsWith matches records where the property starts with prefix.
func (f StringField) StartsWith(prefix string) FilterExpr { return StartsWith(string(f), prefix) }

// EndsWith matches records where the property ends with suffix.
func (f StringField) EndsWith(suffix string) FilterExpr { return EndsWith(string(f), suffix) }

// IsNull matches records where the property is null.
func (f StringField) IsNull() FilterExpr { return IsNull(string(f)) }

// IsNotNull matches records where the property is non-null.
func (f StringField) IsNotNull() FilterExpr { return IsNotNull(string(f)) }

// IsEmpty matches records where the property is null or empty.
func (f StringField) IsEmpty() FilterExpr { return IsEmpty(string(f)) }

// IsNotEmpty matches records where the property is non-null and non-empty.
func (f StringField) IsNotEmpty() FilterExpr { return IsNotEmpty(string(f)) }

// Asc returns an ascending SortSpec for this property.
func (f StringField) Asc() SortSpec {
	return SortSpec{PropertyAPIName: string(f), Direction: "ASC"}
}

// Desc returns a descending SortSpec for this property.
func (f StringField) Desc() SortSpec {
	return SortSpec{PropertyAPIName: string(f), Direction: "DESC"}
}

// EnumField is a strongly-typed ontology enum STRING property descriptor parameterized by enum type E.
type EnumField[E ~string] string

// NewEnumField creates an EnumField for the given property API name.
func NewEnumField[E ~string](name string) EnumField[E] { return EnumField[E](name) }

// Name returns the property API name.
func (f EnumField[E]) Name() string { return string(f) }

// Eq matches records where the enum property equals v.
func (f EnumField[E]) Eq(v E) FilterExpr { return Eq(string(f), string(v)) }

// Ne matches records where the enum property does not equal v.
func (f EnumField[E]) Ne(v E) FilterExpr { return Ne(string(f), string(v)) }

// In matches records where the enum property is one of values.
func (f EnumField[E]) In(values ...E) FilterExpr {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = string(v)
	}
	return In(string(f), out)
}

// NotIn matches records where the enum property is not one of values.
func (f EnumField[E]) NotIn(values ...E) FilterExpr {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = string(v)
	}
	return Nin(string(f), out)
}

// IsNull matches records where the property is null.
func (f EnumField[E]) IsNull() FilterExpr { return IsNull(string(f)) }

// IsNotNull matches records where the property is non-null.
func (f EnumField[E]) IsNotNull() FilterExpr { return IsNotNull(string(f)) }

// Asc returns an ascending SortSpec for this property.
func (f EnumField[E]) Asc() SortSpec {
	return SortSpec{PropertyAPIName: string(f), Direction: "ASC"}
}

// Desc returns a descending SortSpec for this property.
func (f EnumField[E]) Desc() SortSpec {
	return SortSpec{PropertyAPIName: string(f), Direction: "DESC"}
}

// NumberField is a strongly-typed ontology numeric (INTEGER / LONG / DOUBLE) property descriptor.
type NumberField[N NumberConstraint] string

// NewNumberField creates a NumberField for the given property API name.
func NewNumberField[N NumberConstraint](name string) NumberField[N] { return NumberField[N](name) }

// Name returns the property API name.
func (f NumberField[N]) Name() string { return string(f) }

// Eq matches records where the property equals v.
func (f NumberField[N]) Eq(v N) FilterExpr { return Eq(string(f), v) }

// Ne matches records where the property does not equal v.
func (f NumberField[N]) Ne(v N) FilterExpr { return Ne(string(f), v) }

// Gt matches records where the property is strictly greater than v.
func (f NumberField[N]) Gt(v N) FilterExpr { return Gt(string(f), v) }

// Gte matches records where the property is greater than or equal to v.
func (f NumberField[N]) Gte(v N) FilterExpr { return Gte(string(f), v) }

// Lt matches records where the property is strictly less than v.
func (f NumberField[N]) Lt(v N) FilterExpr { return Lt(string(f), v) }

// Lte matches records where the property is less than or equal to v.
func (f NumberField[N]) Lte(v N) FilterExpr { return Lte(string(f), v) }

// In matches records where the property is one of values.
func (f NumberField[N]) In(values ...N) FilterExpr {
	if values == nil {
		values = []N{}
	}
	return In(string(f), values)
}

// NotIn matches records where the property is not one of values.
func (f NumberField[N]) NotIn(values ...N) FilterExpr {
	if values == nil {
		values = []N{}
	}
	return Nin(string(f), values)
}

// IsNull matches records where the property is null.
func (f NumberField[N]) IsNull() FilterExpr { return IsNull(string(f)) }

// IsNotNull matches records where the property is non-null.
func (f NumberField[N]) IsNotNull() FilterExpr { return IsNotNull(string(f)) }

// Asc returns an ascending SortSpec for this property.
func (f NumberField[N]) Asc() SortSpec {
	return SortSpec{PropertyAPIName: string(f), Direction: "ASC"}
}

// Desc returns a descending SortSpec for this property.
func (f NumberField[N]) Desc() SortSpec {
	return SortSpec{PropertyAPIName: string(f), Direction: "DESC"}
}

// DecimalField is a strongly-typed ontology DECIMAL property descriptor accepting json.Number or string values.
type DecimalField string

// NewDecimalField creates a DecimalField for the given property API name.
func NewDecimalField(name string) DecimalField { return DecimalField(name) }

// Name returns the property API name.
func (f DecimalField) Name() string { return string(f) }

func normalizeDecimalArg(v any) string {
	switch x := v.(type) {
	case json.Number:
		return x.String()
	case string:
		return x
	case fmt.Stringer:
		return x.String()
	default:
		return fmt.Sprint(v)
	}
}

func normalizeDecimalArgs(values []any) []string {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = normalizeDecimalArg(v)
	}
	return out
}

// Eq matches records where the decimal property equals v (json.Number or string).
func (f DecimalField) Eq(v any) FilterExpr { return Eq(string(f), normalizeDecimalArg(v)) }

// Ne matches records where the decimal property does not equal v (json.Number or string).
func (f DecimalField) Ne(v any) FilterExpr { return Ne(string(f), normalizeDecimalArg(v)) }

// Gt matches records where the decimal property is strictly greater than v (json.Number or string).
func (f DecimalField) Gt(v any) FilterExpr { return Gt(string(f), normalizeDecimalArg(v)) }

// Gte matches records where the decimal property is greater than or equal to v (json.Number or string).
func (f DecimalField) Gte(v any) FilterExpr { return Gte(string(f), normalizeDecimalArg(v)) }

// Lt matches records where the decimal property is strictly less than v (json.Number or string).
func (f DecimalField) Lt(v any) FilterExpr { return Lt(string(f), normalizeDecimalArg(v)) }

// Lte matches records where the decimal property is less than or equal to v (json.Number or string).
func (f DecimalField) Lte(v any) FilterExpr { return Lte(string(f), normalizeDecimalArg(v)) }

// In matches records where the decimal property is one of values (json.Number or string).
func (f DecimalField) In(values ...any) FilterExpr {
	return In(string(f), normalizeDecimalArgs(values))
}

// NotIn matches records where the decimal property is not one of values (json.Number or string).
func (f DecimalField) NotIn(values ...any) FilterExpr {
	return Nin(string(f), normalizeDecimalArgs(values))
}

// IsNull matches records where the property is null.
func (f DecimalField) IsNull() FilterExpr { return IsNull(string(f)) }

// IsNotNull matches records where the property is non-null.
func (f DecimalField) IsNotNull() FilterExpr { return IsNotNull(string(f)) }

// Asc returns an ascending SortSpec for this property.
func (f DecimalField) Asc() SortSpec {
	return SortSpec{PropertyAPIName: string(f), Direction: "ASC"}
}

// Desc returns a descending SortSpec for this property.
func (f DecimalField) Desc() SortSpec {
	return SortSpec{PropertyAPIName: string(f), Direction: "DESC"}
}

// BoolField is a strongly-typed ontology BOOLEAN property descriptor.
type BoolField string

// NewBoolField creates a BoolField for the given property API name.
func NewBoolField(name string) BoolField { return BoolField(name) }

// Name returns the property API name.
func (f BoolField) Name() string { return string(f) }

// Eq matches records where the boolean property equals v.
func (f BoolField) Eq(v bool) FilterExpr { return Eq(string(f), v) }

// Ne matches records where the boolean property does not equal v.
func (f BoolField) Ne(v bool) FilterExpr { return Ne(string(f), v) }

// IsTrue matches records where the boolean property is true.
func (f BoolField) IsTrue() FilterExpr { return Eq(string(f), true) }

// IsFalse matches records where the boolean property is false.
func (f BoolField) IsFalse() FilterExpr { return Eq(string(f), false) }

// IsNull matches records where the property is null.
func (f BoolField) IsNull() FilterExpr { return IsNull(string(f)) }

// IsNotNull matches records where the property is non-null.
func (f BoolField) IsNotNull() FilterExpr { return IsNotNull(string(f)) }

// DateField is a strongly-typed ontology DATE / TIMESTAMP property descriptor (ISO-8601 strings).
type DateField string

// NewDateField creates a DateField for the given property API name.
func NewDateField(name string) DateField { return DateField(name) }

// Name returns the property API name.
func (f DateField) Name() string { return string(f) }

// Eq matches records where the date/timestamp property equals v.
func (f DateField) Eq(v string) FilterExpr { return Eq(string(f), v) }

// Ne matches records where the date/timestamp property does not equal v.
func (f DateField) Ne(v string) FilterExpr { return Ne(string(f), v) }

// Gt matches records where the date/timestamp property is strictly after v.
func (f DateField) Gt(v string) FilterExpr { return Gt(string(f), v) }

// Gte matches records where the date/timestamp property is on or after v.
func (f DateField) Gte(v string) FilterExpr { return Gte(string(f), v) }

// Lt matches records where the date/timestamp property is strictly before v.
func (f DateField) Lt(v string) FilterExpr { return Lt(string(f), v) }

// Lte matches records where the date/timestamp property is on or before v.
func (f DateField) Lte(v string) FilterExpr { return Lte(string(f), v) }

// In matches records where the date/timestamp property is one of values.
func (f DateField) In(values ...string) FilterExpr {
	if values == nil {
		values = []string{}
	}
	return In(string(f), values)
}

// NotIn matches records where the date/timestamp property is not one of values.
func (f DateField) NotIn(values ...string) FilterExpr {
	if values == nil {
		values = []string{}
	}
	return Nin(string(f), values)
}

// IsNull matches records where the property is null.
func (f DateField) IsNull() FilterExpr { return IsNull(string(f)) }

// IsNotNull matches records where the property is non-null.
func (f DateField) IsNotNull() FilterExpr { return IsNotNull(string(f)) }

// Asc returns an ascending SortSpec for this property.
func (f DateField) Asc() SortSpec {
	return SortSpec{PropertyAPIName: string(f), Direction: "ASC"}
}

// Desc returns a descending SortSpec for this property.
func (f DateField) Desc() SortSpec {
	return SortSpec{PropertyAPIName: string(f), Direction: "DESC"}
}

// ArrayField is a strongly-typed ontology ARRAY property descriptor.
type ArrayField string

// NewArrayField creates an ArrayField for the given property API name.
func NewArrayField(name string) ArrayField { return ArrayField(name) }

// Name returns the property API name.
func (f ArrayField) Name() string { return string(f) }

// Contains matches records where the array property contains element v.
func (f ArrayField) Contains(v any) FilterExpr {
	return FilterExpr{propertyAPIName: string(f), operator: "CONTAINS", value: v, hasValue: true}
}

// IsNull matches records where the property is null.
func (f ArrayField) IsNull() FilterExpr { return IsNull(string(f)) }

// IsNotNull matches records where the property is non-null.
func (f ArrayField) IsNotNull() FilterExpr { return IsNotNull(string(f)) }

// IsEmpty matches records where the array property is null or empty.
func (f ArrayField) IsEmpty() FilterExpr { return IsEmpty(string(f)) }

// IsNotEmpty matches records where the array property is non-null and non-empty.
func (f ArrayField) IsNotEmpty() FilterExpr { return IsNotEmpty(string(f)) }

// StructField is a strongly-typed ontology STRUCT property descriptor.
type StructField string

// NewStructField creates a StructField for the given property API name.
func NewStructField(name string) StructField { return StructField(name) }

// Name returns the property API name.
func (f StructField) Name() string { return string(f) }

// Contains matches records where the serialized struct property contains substring v.
func (f StructField) Contains(v string) FilterExpr { return Contains(string(f), v) }

// Like matches records where the serialized struct property matches SQL LIKE pattern.
func (f StructField) Like(pattern string) FilterExpr { return Like(string(f), pattern) }

// ILike matches records where the serialized struct property matches SQL LIKE pattern case-insensitively.
func (f StructField) ILike(pattern string) FilterExpr { return ILike(string(f), pattern) }

// IsNull matches records where the property is null.
func (f StructField) IsNull() FilterExpr { return IsNull(string(f)) }

// IsNotNull matches records where the property is non-null.
func (f StructField) IsNotNull() FilterExpr { return IsNotNull(string(f)) }

// GeoPointField is a strongly-typed ontology GEOPOINT property descriptor.
type GeoPointField string

// NewGeoPointField creates a GeoPointField for the given property API name.
func NewGeoPointField(name string) GeoPointField { return GeoPointField(name) }

// Name returns the property API name.
func (f GeoPointField) Name() string { return string(f) }

// GeoBbox matches points inside bounding box [minLon, minLat, maxLon, maxLat].
func (f GeoPointField) GeoBbox(minLon, minLat, maxLon, maxLat float64) FilterExpr {
	return GeoBbox(string(f), minLon, minLat, maxLon, maxLat)
}

// GeoWithinDistance matches points within radiusMeters of (centerLat, centerLon).
func (f GeoPointField) GeoWithinDistance(centerLat, centerLon, radiusMeters float64) FilterExpr {
	return GeoWithinDistance(string(f), centerLat, centerLon, radiusMeters)
}

// GeoIntersects matches points intersecting the given GeoJSON geometry.
func (f GeoPointField) GeoIntersects(geometry any) FilterExpr {
	return GeoIntersects(string(f), geometry)
}

// IsNull matches records where the property is null.
func (f GeoPointField) IsNull() FilterExpr { return IsNull(string(f)) }

// IsNotNull matches records where the property is non-null.
func (f GeoPointField) IsNotNull() FilterExpr { return IsNotNull(string(f)) }

// GeoShapeField is a strongly-typed ontology GEOSHAPE property descriptor.
type GeoShapeField string

// NewGeoShapeField creates a GeoShapeField for the given property API name.
func NewGeoShapeField(name string) GeoShapeField { return GeoShapeField(name) }

// Name returns the property API name.
func (f GeoShapeField) Name() string { return string(f) }

// GeoBbox matches shapes intersecting bounding box [minLon, minLat, maxLon, maxLat].
func (f GeoShapeField) GeoBbox(minLon, minLat, maxLon, maxLat float64) FilterExpr {
	return GeoBbox(string(f), minLon, minLat, maxLon, maxLat)
}

// GeoContainsPoint matches shapes containing the point (pointLat, pointLon).
func (f GeoShapeField) GeoContainsPoint(pointLat, pointLon float64) FilterExpr {
	return GeoContainsPoint(string(f), pointLat, pointLon)
}

// GeoIntersects matches shapes intersecting the given GeoJSON geometry.
func (f GeoShapeField) GeoIntersects(geometry any) FilterExpr {
	return GeoIntersects(string(f), geometry)
}

// IsNull matches records where the property is null.
func (f GeoShapeField) IsNull() FilterExpr { return IsNull(string(f)) }

// IsNotNull matches records where the property is non-null.
func (f GeoShapeField) IsNotNull() FilterExpr { return IsNotNull(string(f)) }

// MediaField is a strongly-typed ontology MEDIA_REF / MEDIA_LIST property descriptor.
type MediaField string

// NewMediaField creates a MediaField for the given property API name.
func NewMediaField(name string) MediaField { return MediaField(name) }

// Name returns the property API name.
func (f MediaField) Name() string { return string(f) }

// IsNull matches records where the media property is null.
func (f MediaField) IsNull() FilterExpr { return IsNull(string(f)) }

// IsNotNull matches records where the media property is non-null.
func (f MediaField) IsNotNull() FilterExpr { return IsNotNull(string(f)) }

// IsEmpty matches records where the media property is null or empty.
func (f MediaField) IsEmpty() FilterExpr { return IsEmpty(string(f)) }

// IsNotEmpty matches records where the media property is non-null and non-empty.
func (f MediaField) IsNotEmpty() FilterExpr { return IsNotEmpty(string(f)) }

// TimeSeriesField is a strongly-typed ontology TIME_SERIES property descriptor.
type TimeSeriesField string

// NewTimeSeriesField creates a TimeSeriesField for the given property API name.
func NewTimeSeriesField(name string) TimeSeriesField { return TimeSeriesField(name) }

// Name returns the property API name.
func (f TimeSeriesField) Name() string { return string(f) }

// TsHasData matches records that have at least one time-series data point in window.
func (f TimeSeriesField) TsHasData(window *TsWindow) FilterExpr {
	return TsHasData(string(f), window)
}

// TsNoData matches records that have no time-series data points in window.
func (f TimeSeriesField) TsNoData(window *TsWindow) FilterExpr {
	return TsNoData(string(f), window)
}

// TsAggCompare matches records whose window aggregate satisfies op threshold.
func (f TimeSeriesField) TsAggCompare(agg, op string, threshold float64, window *TsWindow) FilterExpr {
	return TsAggCompare(string(f), agg, op, threshold, window)
}

// TsLatestEq matches records whose latest point equals value.
func (f TimeSeriesField) TsLatestEq(value any, window *TsWindow) FilterExpr {
	return TsLatestEq(string(f), value, window)
}

// TsAnyMatch matches records containing any of values within window.
func (f TimeSeriesField) TsAnyMatch(values any, window *TsWindow) FilterExpr {
	return TsAnyMatch(string(f), values, window)
}

// TsMatchCount matches records with at least minCount points matching values within window.
func (f TimeSeriesField) TsMatchCount(values any, minCount int, window *TsWindow) FilterExpr {
	return TsMatchCount(string(f), values, minCount, window)
}
