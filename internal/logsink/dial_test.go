package logsink_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/logsink"
)

// Only Dial's refusals are tested here: they return before any connection.
// A successful dial needs a real Valkey, which a unit test does not have.

func TestDialErrorOnAMalformedURLDoesNotRepeatItsPassword(t *testing.T) {
	// The error reaches startup logs; url.Parse's own error quotes the
	// whole URL, password included.
	_, err := logsink.Dial(context.Background(), "redis://openplan:s3cr3t-pa55@valkey:notaport")

	require.Error(t, err)
	assert.NotContains(t, err.Error(), "s3cr3t-pa55")
}

func TestDialRefusesAURLThatSelectsAnotherDatabase(t *testing.T) {
	// The Valkey users may not SELECT, so this would otherwise fail later
	// as a NOPERM on every new connection.
	_, err := logsink.Dial(context.Background(), "redis://valkey:6379/1")

	assert.ErrorContains(t, err, "database 1")
}
