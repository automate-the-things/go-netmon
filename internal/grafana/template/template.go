// Package template turns dashboard specifications into Grafana dashboards, checks
// them and writes them to a provisioning directory.
package template

import "fmt"

// Engine checks Grafana dashboards before they are written
type Engine struct{}

// New creates a new template engine
func New() *Engine {
	return &Engine{}
}

// Validate checks dashboard JSON structure
func (e *Engine) Validate(dashboard *Dashboard) error {
	if dashboard == nil {
		return fmt.Errorf("dashboard is nil")
	}

	if dashboard.UID == "" {
		return fmt.Errorf("dashboard UID is required")
	}

	if dashboard.Title == "" {
		return fmt.Errorf("dashboard title is required")
	}

	if dashboard.SchemaVersion == 0 {
		return fmt.Errorf("dashboard schema version is required")
	}

	if dashboard.Templating == nil {
		return fmt.Errorf("dashboard templating is required")
	}

	if dashboard.Time == nil {
		return fmt.Errorf("dashboard time range is required")
	}

	// Validate panel IDs are at least 1 and unique
	panelIDs := make(map[int]bool)
	for _, panel := range dashboard.Panels {
		if panel.ID < 1 {
			return fmt.Errorf("panel ID must be >= 1, got: %d", panel.ID)
		}
		if panelIDs[panel.ID] {
			return fmt.Errorf("duplicate panel ID: %d", panel.ID)
		}
		panelIDs[panel.ID] = true

		// Validate panel type
		if panel.Type == "" {
			return fmt.Errorf("panel type is required for panel %d", panel.ID)
		}

		// Validate grid position
		if panel.GridPos == nil {
			return fmt.Errorf("panel grid position is required for panel %d", panel.ID)
		}
		if err := validateGridPos(panel.GridPos); err != nil {
			return fmt.Errorf("invalid grid position for panel %d: %w", panel.ID, err)
		}
	}

	// Validate variables
	varNames := make(map[string]bool)
	for _, variable := range dashboard.Templating.List {
		if variable.Name == "" {
			return fmt.Errorf("variable name is required")
		}
		if varNames[variable.Name] {
			return fmt.Errorf("duplicate variable name: %s", variable.Name)
		}
		varNames[variable.Name] = true
	}

	return nil
}

// validateGridPos validates a grid position
func validateGridPos(pos *GridPos) error {
	if pos.W < 1 || pos.W > 24 {
		return fmt.Errorf("width must be 1-24, got: %d", pos.W)
	}
	if pos.H < 1 {
		return fmt.Errorf("height must be >= 1, got: %d", pos.H)
	}
	if pos.X < 0 || pos.X >= 24 {
		return fmt.Errorf("x position must be 0-23, got: %d", pos.X)
	}
	if pos.Y < 0 {
		return fmt.Errorf("y position must be >= 0, got: %d", pos.Y)
	}
	if pos.X+pos.W > 24 {
		return fmt.Errorf("panel extends beyond grid width: x=%d + w=%d > 24", pos.X, pos.W)
	}
	return nil
}
