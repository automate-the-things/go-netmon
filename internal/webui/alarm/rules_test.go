package alarm

import (
	"reflect"
	"testing"
	"time"

	"github.com/jeremyhahn/go-netmon/internal/config"
)

// TestRulesFromCarriesEveryField checks each configured field reaches its rule, in order, with "for" parsed.
func TestRulesFromCarriesEveryField(t *testing.T) {
	got := RulesFrom([]config.AlarmRule{
		{
			Name:        "DeviceUnreachable",
			Expr:        "gonetmon_device_unreachable == 1",
			Severity:    "critical",
			Summary:     "A device has stopped answering SNMP",
			Description: "The values are the last ones it reported.",
			For:         "2m",
		},
		{Name: "Slow", Expr: "slow", Severity: "warning", For: "1h30m"},
		{Name: "Note", Expr: "note", Severity: "info"},
	})

	want := []Rule{
		{
			Name:        "DeviceUnreachable",
			Expr:        "gonetmon_device_unreachable == 1",
			Severity:    SeverityCritical,
			Summary:     "A device has stopped answering SNMP",
			Description: "The values are the last ones it reported.",
			For:         2 * time.Minute,
		},
		{Name: "Slow", Expr: "slow", Severity: SeverityWarning, For: 90 * time.Minute},
		{Name: "Note", Expr: "note", Severity: SeverityInfo},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("RulesFrom =\n%+v\nwant\n%+v", got, want)
	}
}

// TestRulesFromNothingIsNoRules checks an absent alarms section yields no rules.
func TestRulesFromNothingIsNoRules(t *testing.T) {
	if got := RulesFrom(nil); len(got) != 0 {
		t.Errorf("RulesFrom(nil) = %+v, want none", got)
	}
}
