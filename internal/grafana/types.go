// Package grafana models the Grafana dashboard JSON schema this project emits.
package grafana

// Dashboard represents a Grafana dashboard
type Dashboard struct {
	UID           string      `json:"uid,omitempty"`
	Title         string      `json:"title"`
	Tags          []string    `json:"tags,omitempty"`
	Timezone      string      `json:"timezone"`
	SchemaVersion int         `json:"schemaVersion"`
	Version       int         `json:"version"`
	Refresh       string      `json:"refresh,omitempty"`
	Time          TimeRange   `json:"time"`
	Panels        []Panel     `json:"panels"`
	Templating    Templating  `json:"templating"`
	Annotations   Annotations `json:"annotations,omitempty"`
	Editable      bool        `json:"editable"`
	Description   string      `json:"description,omitempty"`
}

// TimeRange represents the dashboard time range
type TimeRange struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// Templating contains dashboard variables
type Templating struct {
	List []Variable `json:"list"`
}

// Variable represents a dashboard variable
type Variable struct {
	Type           string           `json:"type"`
	Name           string           `json:"name"`
	Label          string           `json:"label,omitempty"`
	DataSource     *DataSourceRef   `json:"datasource,omitempty"`
	Query          interface{}      `json:"query,omitempty"`
	Regex          string           `json:"regex,omitempty"`
	Multi          bool             `json:"multi"`
	IncludeAll     bool             `json:"includeAll"`
	AllValue       string           `json:"allValue,omitempty"`
	Refresh        int              `json:"refresh,omitempty"`
	Options        []VariableOption `json:"options,omitempty"`
	Current        *VariableOption  `json:"current,omitempty"`
	Hide           int              `json:"hide,omitempty"`
	Definition     string           `json:"definition,omitempty"`
	Sort           int              `json:"sort,omitempty"`
	TagsQuery      string           `json:"tagsQuery,omitempty"`
	TagValuesQuery string           `json:"tagValuesQuery,omitempty"`
	UseTags        bool             `json:"useTags,omitempty"`
}

// VariableOption represents a variable option
type VariableOption struct {
	Text     string `json:"text"`
	Value    string `json:"value"`
	Selected bool   `json:"selected"`
}

// VariableQuery represents a Grafana 12.x variable query object
type VariableQuery struct {
	Query string `json:"query"`
	RefID string `json:"refId"`
}

// DataSourceRef references a Grafana datasource
type DataSourceRef struct {
	Type string `json:"type"`
	UID  string `json:"uid,omitempty"`
}

// Panel represents a dashboard panel
type Panel struct {
	ID              int                    `json:"id"`
	Type            string                 `json:"type"`
	Title           string                 `json:"title"`
	GridPos         GridPos                `json:"gridPos"`
	Targets         []Target               `json:"targets"`
	FieldConfig     FieldConfig            `json:"fieldConfig,omitempty"`
	Options         map[string]interface{} `json:"options,omitempty"`
	Description     string                 `json:"description,omitempty"`
	Transparent     bool                   `json:"transparent,omitempty"`
	Links           []PanelLink            `json:"links,omitempty"`
	Repeat          string                 `json:"repeat,omitempty"`
	RepeatDirection string                 `json:"repeatDirection,omitempty"`
	DataSource      *DataSourceRef         `json:"datasource,omitempty"`
	MaxPerRow       int                    `json:"maxPerRow,omitempty"`
}

// GridPos defines panel position and size
type GridPos struct {
	H int `json:"h"` // Height
	W int `json:"w"` // Width (1-24)
	X int `json:"x"` // X position
	Y int `json:"y"` // Y position
}

// Target represents a panel query target
type Target struct {
	Expr           string         `json:"expr"`
	RefID          string         `json:"refId"`
	LegendFormat   string         `json:"legendFormat,omitempty"`
	Interval       string         `json:"interval,omitempty"`
	Format         string         `json:"format,omitempty"`
	Instant        bool           `json:"instant,omitempty"`
	Range          bool           `json:"range,omitempty"`
	IntervalFactor int            `json:"intervalFactor,omitempty"`
	DataSource     *DataSourceRef `json:"datasource,omitempty"`
	Hide           bool           `json:"hide,omitempty"`
	Exemplar       bool           `json:"exemplar,omitempty"`
}

// FieldConfig contains field configuration
type FieldConfig struct {
	Defaults  FieldConfigDefaults   `json:"defaults,omitempty"`
	Overrides []FieldConfigOverride `json:"overrides,omitempty"`
}

// FieldConfigDefaults contains default field settings
type FieldConfigDefaults struct {
	Unit        string                 `json:"unit,omitempty"`
	Min         *float64               `json:"min,omitempty"`
	Max         *float64               `json:"max,omitempty"`
	Decimals    *int                   `json:"decimals,omitempty"`
	Color       *ColorConfig           `json:"color,omitempty"`
	Thresholds  *ThresholdsConfig      `json:"thresholds,omitempty"`
	Mappings    []ValueMapping         `json:"mappings,omitempty"`
	Links       []DataLink             `json:"links,omitempty"`
	NoValue     string                 `json:"noValue,omitempty"`
	DisplayName string                 `json:"displayName,omitempty"`
	Custom      map[string]interface{} `json:"custom,omitempty"`
}

// FieldConfigOverride allows field-specific overrides
type FieldConfigOverride struct {
	Matcher    FieldMatcher    `json:"matcher"`
	Properties []FieldProperty `json:"properties"`
}

// FieldMatcher identifies fields to override
type FieldMatcher struct {
	ID      string `json:"id"`
	Options string `json:"options,omitempty"`
}

// FieldProperty defines an override property
type FieldProperty struct {
	ID    string      `json:"id"`
	Value interface{} `json:"value"`
}

// ColorConfig defines color settings
type ColorConfig struct {
	Mode       string `json:"mode,omitempty"`
	FixedColor string `json:"fixedColor,omitempty"`
	SeriesBy   string `json:"seriesBy,omitempty"`
}

// ThresholdsConfig defines threshold settings
type ThresholdsConfig struct {
	Mode  string      `json:"mode"`
	Steps []Threshold `json:"steps"`
}

// Threshold represents a single threshold
type Threshold struct {
	Color string   `json:"color"`
	Value *float64 `json:"value"`
}

// ValueMapping maps values to text/colors
type ValueMapping struct {
	Type    string                 `json:"type"`
	Options map[string]interface{} `json:"options"`
}

// DataLink represents a data link
type DataLink struct {
	Title       string `json:"title"`
	URL         string `json:"url"`
	TargetBlank bool   `json:"targetBlank,omitempty"`
}

// PanelLink represents a panel link
type PanelLink struct {
	Title       string `json:"title"`
	URL         string `json:"url"`
	TargetBlank bool   `json:"targetBlank,omitempty"`
}

// Annotations contains dashboard annotations
type Annotations struct {
	List []Annotation `json:"list,omitempty"`
}

// Annotation represents a dashboard annotation
type Annotation struct {
	Name       string `json:"name"`
	DataSource string `json:"datasource"`
	Enable     bool   `json:"enable"`
	IconColor  string `json:"iconColor,omitempty"`
	Query      string `json:"query,omitempty"`
}
