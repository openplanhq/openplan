package temporal_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/vishu42/openplan/internal/temporal"
)

func TestDialWithoutAnAddressIsAnInvalidConfig(t *testing.T) {
	// Whitespace is no address: a blank env var must not dial localhost.
	_, err := temporal.Dial(context.Background(), temporal.Config{Address: "  "})

	assert.ErrorIs(t, err, temporal.ErrInvalidConfig)
}

func TestDialWithACanceledContextFailsWithoutDialing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := temporal.Dial(ctx, temporal.Config{Address: "temporal.invalid:7233"})

	assert.ErrorIs(t, err, context.Canceled)
}
