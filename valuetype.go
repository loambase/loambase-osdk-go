package osdk

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// ValueTypeMeta describes semantic ValueType metadata registered in a LoamBase workspace.
// UnmarshalJSON seamlessly parses both the real backend ValueTypeSpecDTO (where unit is an
// object {symbol, dimension, ...} and polarity is nested under semantics) and flat legacy shapes.
type ValueTypeMeta struct {
	Name        string   `json:"name,omitempty"`
	APIName     string   `json:"apiName,omitempty"`
	DisplayName string   `json:"displayName,omitempty"`
	Description string   `json:"description,omitempty"`
	BaseType    string   `json:"baseType,omitempty"`
	Unit        string   `json:"unit,omitempty"`
	Dimension   string   `json:"dimension,omitempty"`
	Polarity    string   `json:"polarity,omitempty"`
	MinVal      *float64 `json:"minVal,omitempty"`
	MaxVal      *float64 `json:"maxVal,omitempty"`
}

// EffectiveName returns the canonical ValueType identifier (preferring Name over APIName).
func (v ValueTypeMeta) EffectiveName() string {
	if v.Name != "" {
		return v.Name
	}
	return v.APIName
}

// UnmarshalJSON decodes both real ValueTypeSpecDTO JSON and flat legacy ValueType JSON.
func (v *ValueTypeMeta) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}

	var raw struct {
		Name         string          `json:"name"`
		APIName      string          `json:"apiName"`
		APINameSnake string          `json:"api_name"`
		DisplayName  string          `json:"displayName"`
		Description  string          `json:"description"`
		BaseType     string          `json:"baseType"`
		Unit         json.RawMessage `json:"unit"`
		Dimension    string          `json:"dimension"`
		Polarity     string          `json:"polarity"`
		MinVal       *float64        `json:"minVal"`
		MinValSnake  *float64        `json:"min_val"`
		MaxVal       *float64        `json:"maxVal"`
		MaxValSnake  *float64        `json:"max_val"`
		Semantics    *struct {
			Polarity string `json:"polarity"`
		} `json:"semantics"`
		Validation *struct {
			Min *float64 `json:"min"`
			Max *float64 `json:"max"`
		} `json:"validation"`
	}
	if err := json.Unmarshal(trimmed, &raw); err != nil {
		return err
	}

	apiName := strings.TrimSpace(raw.APIName)
	if apiName == "" {
		apiName = strings.TrimSpace(raw.APINameSnake)
	}
	name := strings.TrimSpace(raw.Name)
	if name == "" {
		name = apiName
	}
	if apiName == "" {
		apiName = name
	}

	unitStr := ""
	unitDim := ""
	unitTrimmed := bytes.TrimSpace(raw.Unit)
	if len(unitTrimmed) > 0 && !bytes.Equal(unitTrimmed, []byte("null")) {
		switch unitTrimmed[0] {
		case '"':
			_ = json.Unmarshal(unitTrimmed, &unitStr)
		case '{':
			var unitObj struct {
				Symbol    string `json:"symbol"`
				Code      string `json:"code"`
				Name      string `json:"name"`
				Dimension string `json:"dimension"`
			}
			if err := json.Unmarshal(unitTrimmed, &unitObj); err != nil {
				return fmt.Errorf("osdk: decode value type unit: %w", err)
			}
			unitStr = strings.TrimSpace(unitObj.Symbol)
			if unitStr == "" {
				unitStr = strings.TrimSpace(unitObj.Code)
			}
			if unitStr == "" {
				unitStr = strings.TrimSpace(unitObj.Name)
			}
			unitDim = strings.TrimSpace(unitObj.Dimension)
		}
	}

	dimension := strings.TrimSpace(raw.Dimension)
	if dimension == "" {
		dimension = unitDim
	}

	polarity := strings.TrimSpace(raw.Polarity)
	if polarity == "" && raw.Semantics != nil {
		polarity = strings.TrimSpace(raw.Semantics.Polarity)
	}

	minVal := raw.MinVal
	if minVal == nil {
		minVal = raw.MinValSnake
	}
	if minVal == nil && raw.Validation != nil {
		minVal = raw.Validation.Min
	}

	maxVal := raw.MaxVal
	if maxVal == nil {
		maxVal = raw.MaxValSnake
	}
	if maxVal == nil && raw.Validation != nil {
		maxVal = raw.Validation.Max
	}

	*v = ValueTypeMeta{
		Name:        name,
		APIName:     apiName,
		DisplayName: strings.TrimSpace(raw.DisplayName),
		Description: strings.TrimSpace(raw.Description),
		BaseType:    strings.TrimSpace(raw.BaseType),
		Unit:        unitStr,
		Dimension:   dimension,
		Polarity:    polarity,
		MinVal:      minVal,
		MaxVal:      maxVal,
	}
	return nil
}
