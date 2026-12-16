package authentication_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/authentication"
)

func TestAUserCodeIsReadHoweverItWasTyped(t *testing.T) {
	// The stored form is the eight letters alone, in capitals.
	for _, typed := range []string{"WDJBMJHT", "WDJB-MJHT", "wdjb-mjht", " wdjb mjht "} {
		t.Run(typed, func(t *testing.T) {
			code, ok := authentication.NormalizeDeviceUserCode(typed)

			require.True(t, ok)
			assert.Equal(t, "WDJBMJHT", code)
		})
	}
}

func TestWhatCannotBeAUserCodeIsRefusedWithoutALookup(t *testing.T) {
	tests := map[string]string{
		"empty":                       "",
		"seven letters":               "WDJB-MJH",
		"nine letters":                "WDJB-MJHTT",
		"a vowel, which no code has":  "WDJA-MJHT",
		"a digit":                     "WDJ8-MJHT",
		"a path separator":            "WDJB/MJHT",
		"a letter outside the latin":  "WDJB-MJHŤ",
		"a wildcard for a like query": "WDJB-MJH%",
	}
	for name, typed := range tests {
		t.Run(name, func(t *testing.T) {
			_, ok := authentication.NormalizeDeviceUserCode(typed)

			assert.False(t, ok)
		})
	}
}

func TestAUserCodeIsShownInTwoGroupsOfFour(t *testing.T) {
	assert.Equal(t, "WDJB-MJHT", authentication.FormatDeviceUserCode("WDJBMJHT"))
}

func TestAMintedUserCodeIsOneAPersonCanTypeBack(t *testing.T) {
	minted, err := authentication.NewDeviceUserCode()
	require.NoError(t, err)

	typedBack, ok := authentication.NormalizeDeviceUserCode(authentication.FormatDeviceUserCode(minted))

	require.True(t, ok)
	assert.Equal(t, minted, typedBack)
}

func TestAClientNameIsReducedToOnePrintableBoundedLine(t *testing.T) {
	tests := []struct {
		name string
		sent string
		want string
	}{
		{"a hostname is kept", "priya-macbook", "priya-macbook"},
		{"surrounding space is dropped", "  priya-macbook \n", "priya-macbook"},
		{"a line break inside is dropped, so it can't forge a second line", "laptop\nApproved by admin", "laptopApproved by admin"},
		{"a terminal escape is dropped", "lap\x1b[31mtop", "lap[31mtop"},
		{"letters outside ASCII are dropped, so none can pass for another", "lаptop", "lptop"},
		// 70 letters in, the first 64 out.
		{"a long name is cut at 64", strings.Repeat("a", 70), strings.Repeat("a", 64)},
		{"nothing left reads as a command line", "\t\n", "a command line"},
		{"no name reads as a command line", "", "a command line"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, authentication.NormalizeDeviceClientName(test.sent))
		})
	}
}
