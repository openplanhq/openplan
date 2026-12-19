package temporal

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"go.temporal.io/sdk/client"
	temporallog "go.temporal.io/sdk/log"
)

const defaultNamespace = "default"

var ErrInvalidConfig = errors.New("temporal: invalid config")

type Config struct {
	Address   string
	Namespace string
}

func Dial(ctx context.Context, cfg Config) (client.Client, error) {
	address := strings.TrimSpace(cfg.Address)
	if address == "" {
		return nil, fmt.Errorf("%w: address is required", ErrInvalidConfig)
	}

	select {
	case <-ctx.Done():
		return nil, fmt.Errorf("dial temporal: %w", ctx.Err())
	default:
	}

	namespace := strings.TrimSpace(cfg.Namespace)
	if namespace == "" {
		namespace = defaultNamespace
	}

	temporalClient, err := client.DialContext(ctx, client.Options{
		HostPort:  address,
		Namespace: namespace,
		// The process's logger, set at startup, rather than Temporal's own
		// text on stdout: the SDK's lines, and what workflows and activities
		// log through it with their workflow and activity fields, come out in
		// the process's one format.
		Logger: temporallog.NewStructuredLogger(slog.Default()),
	})
	if err != nil {
		return nil, fmt.Errorf("dial temporal: %w", err)
	}

	return temporalClient, nil
}
