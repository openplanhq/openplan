package domain_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/domain"
)

func TestRunPhase_Valid(t *testing.T) {
	cases := map[domain.RunPhase]bool{
		domain.RunPhasePlan:  true,
		domain.RunPhaseApply: true,
		"":                   false,
		"destroy":            false,
	}
	for phase, want := range cases {
		t.Run(string(phase), func(t *testing.T) {
			assert.Equal(t, want, phase.Valid())
		})
	}
}

func TestRunLogName_NamesPhaseAndSequence(t *testing.T) {
	cases := map[string]struct {
		phase domain.RunPhase
		seq   int
		want  string
	}{
		"first plan log":  {phase: domain.RunPhasePlan, seq: 1, want: "plan-1"},
		"second plan log": {phase: domain.RunPhasePlan, seq: 2, want: "plan-2"},
		"first apply log": {phase: domain.RunPhaseApply, seq: 1, want: "apply-1"},
		"multi-digit seq": {phase: domain.RunPhaseApply, seq: 12, want: "apply-12"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := domain.RunLogName(tc.phase, tc.seq)

			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestRunLogName_NameItMintsPassesValidLogName(t *testing.T) {
	// The workflow mints the name and the executor checks it with
	// ValidLogName; a minted name the check refused would lose the log.
	name, err := domain.RunLogName(domain.RunPhaseApply, 99)

	require.NoError(t, err)
	assert.True(t, domain.ValidLogName(name))
}

func TestRunLogName_RefusesSequenceBelowOne(t *testing.T) {
	cases := map[string]int{"zero": 0, "negative": -1}
	for name, seq := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := domain.RunLogName(domain.RunPhasePlan, seq)

			assert.Error(t, err)
		})
	}
}

func TestRunLogName_RefusesUnknownPhase(t *testing.T) {
	cases := []domain.RunPhase{"", "destroy", "../plan"}
	for _, phase := range cases {
		t.Run(string(phase), func(t *testing.T) {
			_, err := domain.RunLogName(phase, 1)

			assert.Error(t, err)
		})
	}
}

func TestValidLogName_AcceptsOneLowercasePathSegment(t *testing.T) {
	// 63 characters is the limit: a letter then up to 62 more.
	cases := []string{"plan-1", "a", "apply-12", "a" + strings.Repeat("b", 62)}
	for _, name := range cases {
		t.Run(name, func(t *testing.T) {
			assert.True(t, domain.ValidLogName(name))
		})
	}
}

func TestValidLogName_RefusesAnythingButOneLowercasePathSegment(t *testing.T) {
	// The name is a file name on the executor and a segment of an object key
	// and an API path.
	cases := map[string]string{
		"empty":              "",
		"too long":           "a" + strings.Repeat("b", 63),
		"starts with digit":  "1-plan",
		"starts with hyphen": "-plan",
		"uppercase":          "Plan-1",
		"slash":              "plan/1",
		"parent segment":     "..",
		"dot":                "plan.1",
		"underscore":         "plan_1",
		"trailing newline":   "plan-1\n",
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			assert.False(t, domain.ValidLogName(input))
		})
	}
}

func TestRunKeyID_JoinsTenantAndRun(t *testing.T) {
	// The control plane and the executor each derive the key's name, so they
	// must agree on one spelling.
	assert.Equal(t, "tenant-a/run-1", domain.RunKeyID("tenant-a", "run-1"))
}
