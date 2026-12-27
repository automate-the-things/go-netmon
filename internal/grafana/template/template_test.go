package template

import "testing"

func TestValidate(t *testing.T) {
	engine := New()

	tests := []struct {
		name      string
		dashboard *Dashboard
		wantErr   bool
	}{
		{
			name:      "nil dashboard",
			dashboard: nil,
			wantErr:   true,
		},
		{
			name: "missing UID",
			dashboard: &Dashboard{
				Title:         "Test",
				SchemaVersion: 39,
				Templating:    &Templating{List: []Variable{}},
				Time:          &TimeRange{From: "now-6h", To: "now"},
			},
			wantErr: true,
		},
		{
			name: "missing title",
			dashboard: &Dashboard{
				UID:           "test",
				SchemaVersion: 39,
				Templating:    &Templating{List: []Variable{}},
				Time:          &TimeRange{From: "now-6h", To: "now"},
			},
			wantErr: true,
		},
		{
			name: "missing schema version",
			dashboard: &Dashboard{
				UID:        "test",
				Title:      "Test",
				Templating: &Templating{List: []Variable{}},
				Time:       &TimeRange{From: "now-6h", To: "now"},
			},
			wantErr: true,
		},
		{
			name: "missing templating",
			dashboard: &Dashboard{
				UID:           "test",
				Title:         "Test",
				SchemaVersion: 39,
				Time:          &TimeRange{From: "now-6h", To: "now"},
			},
			wantErr: true,
		},
		{
			name: "missing time range",
			dashboard: &Dashboard{
				UID:           "test",
				Title:         "Test",
				SchemaVersion: 39,
				Templating:    &Templating{List: []Variable{}},
			},
			wantErr: true,
		},
		{
			name: "valid dashboard",
			dashboard: &Dashboard{
				UID:           "test",
				Title:         "Test",
				SchemaVersion: 39,
				Templating:    &Templating{List: []Variable{}},
				Time:          &TimeRange{From: "now-6h", To: "now"},
				Panels:        []Panel{},
			},
			wantErr: false,
		},
		{
			name: "valid dashboard with panels",
			dashboard: &Dashboard{
				UID:           "test",
				Title:         "Test",
				SchemaVersion: 39,
				Templating:    &Templating{List: []Variable{}},
				Time:          &TimeRange{From: "now-6h", To: "now"},
				Panels: []Panel{
					{
						ID:    1,
						Type:  "graph",
						Title: "Panel 1",
						GridPos: &GridPos{
							H: 8,
							W: 12,
							X: 0,
							Y: 0,
						},
					},
				},
			},
			wantErr: false,
		},
		{
			name: "duplicate panel IDs",
			dashboard: &Dashboard{
				UID:           "test",
				Title:         "Test",
				SchemaVersion: 39,
				Templating:    &Templating{List: []Variable{}},
				Time:          &TimeRange{From: "now-6h", To: "now"},
				Panels: []Panel{
					{
						ID:    1,
						Type:  "graph",
						Title: "Panel 1",
						GridPos: &GridPos{
							H: 8,
							W: 12,
							X: 0,
							Y: 0,
						},
					},
					{
						ID:    1,
						Type:  "graph",
						Title: "Panel 2",
						GridPos: &GridPos{
							H: 8,
							W: 12,
							X: 12,
							Y: 0,
						},
					},
				},
			},
			wantErr: true,
		},
		{
			name: "invalid panel ID",
			dashboard: &Dashboard{
				UID:           "test",
				Title:         "Test",
				SchemaVersion: 39,
				Templating:    &Templating{List: []Variable{}},
				Time:          &TimeRange{From: "now-6h", To: "now"},
				Panels: []Panel{
					{
						ID:    0,
						Type:  "graph",
						Title: "Panel 1",
						GridPos: &GridPos{
							H: 8,
							W: 12,
							X: 0,
							Y: 0,
						},
					},
				},
			},
			wantErr: true,
		},
		{
			name: "missing panel type",
			dashboard: &Dashboard{
				UID:           "test",
				Title:         "Test",
				SchemaVersion: 39,
				Templating:    &Templating{List: []Variable{}},
				Time:          &TimeRange{From: "now-6h", To: "now"},
				Panels: []Panel{
					{
						ID:    1,
						Title: "Panel 1",
						GridPos: &GridPos{
							H: 8,
							W: 12,
							X: 0,
							Y: 0,
						},
					},
				},
			},
			wantErr: true,
		},
		{
			name: "missing grid position",
			dashboard: &Dashboard{
				UID:           "test",
				Title:         "Test",
				SchemaVersion: 39,
				Templating:    &Templating{List: []Variable{}},
				Time:          &TimeRange{From: "now-6h", To: "now"},
				Panels: []Panel{
					{
						ID:    1,
						Type:  "graph",
						Title: "Panel 1",
					},
				},
			},
			wantErr: true,
		},
		{
			name: "duplicate variable names",
			dashboard: &Dashboard{
				UID:           "test",
				Title:         "Test",
				SchemaVersion: 39,
				Templating: &Templating{
					List: []Variable{
						{Name: "device", Type: "query"},
						{Name: "device", Type: "query"},
					},
				},
				Time:   &TimeRange{From: "now-6h", To: "now"},
				Panels: []Panel{},
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := engine.Validate(tt.dashboard)
			if (err != nil) != tt.wantErr {
				t.Errorf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestValidateGridPos(t *testing.T) {
	tests := []struct {
		name    string
		pos     *GridPos
		wantErr bool
	}{
		{
			name:    "valid position",
			pos:     &GridPos{H: 8, W: 12, X: 0, Y: 0},
			wantErr: false,
		},
		{
			name:    "width too small",
			pos:     &GridPos{H: 8, W: 0, X: 0, Y: 0},
			wantErr: true,
		},
		{
			name:    "width too large",
			pos:     &GridPos{H: 8, W: 25, X: 0, Y: 0},
			wantErr: true,
		},
		{
			name:    "height too small",
			pos:     &GridPos{H: 0, W: 12, X: 0, Y: 0},
			wantErr: true,
		},
		{
			name:    "negative x",
			pos:     &GridPos{H: 8, W: 12, X: -1, Y: 0},
			wantErr: true,
		},
		{
			name:    "x too large",
			pos:     &GridPos{H: 8, W: 12, X: 24, Y: 0},
			wantErr: true,
		},
		{
			name:    "negative y",
			pos:     &GridPos{H: 8, W: 12, X: 0, Y: -1},
			wantErr: true,
		},
		{
			name:    "panel extends beyond grid",
			pos:     &GridPos{H: 8, W: 12, X: 13, Y: 0},
			wantErr: true,
		},
		{
			name:    "full width panel",
			pos:     &GridPos{H: 8, W: 24, X: 0, Y: 0},
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateGridPos(tt.pos)
			if (err != nil) != tt.wantErr {
				t.Errorf("validateGridPos() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}
