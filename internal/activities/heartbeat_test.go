package activities_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/testsuite"

	"github.com/vishu42/openplan/internal/activities"
)

// runHeartbeating runs fn as an activity wrapped in Heartbeating, and returns
// how many heartbeats Temporal got with fn's error.
func runHeartbeating(fn func(context.Context) error) (int64, error) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestActivityEnvironment()
	var beats atomic.Int64
	env.SetOnActivityHeartbeatListener(func(*activity.Info, converter.EncodedValues) { beats.Add(1) })
	env.RegisterActivityWithOptions(activities.Heartbeating(fn), activity.RegisterOptions{Name: "work"})
	_, err := env.ExecuteActivity("work")
	return beats.Load(), err
}

func TestHeartbeatingReportsWhileTheActivityWorks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// A minute of work spans at least two 20-second heartbeat intervals.
		beats, err := runHeartbeating(func(context.Context) error {
			time.Sleep(time.Minute)
			return nil
		})

		require.NoError(t, err)
		assert.Positive(t, beats)
	})
}

func TestHeartbeatingReturnsTheActivitysError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, err := runHeartbeating(func(context.Context) error { return errors.New("database unavailable") })

		assert.ErrorContains(t, err, "database unavailable")
	})
}
