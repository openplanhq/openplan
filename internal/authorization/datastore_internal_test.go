package authorization

// Internal: whether the datastore offers OpenFGA a typed-query backend is a
// contract with OpenFGA, not with openplan's callers, so no public method
// shows it. It passes against v1.23.0 with or without the override, because
// upstream's Postgres returns nil too; it fails once an upgrade brings a real
// querier and the override is gone.

import (
	"testing"

	openfgav1 "github.com/openfga/api/proto/openfga/v1"
	"github.com/openfga/openfga/pkg/storage/postgres"
	"github.com/stretchr/testify/assert"
)

func TestDatastoreOffersOpenFGANoQuerier(t *testing.T) {
	// Built around a zero upstream datastore: newDatastore pings Postgres, and
	// choosing a querier needs no connection.
	store := &Datastore{wholeReads: wholeReads{&postgres.Datastore{}}}

	for _, consistency := range []openfgav1.ConsistencyPreference{
		openfgav1.ConsistencyPreference_UNSPECIFIED,
		openfgav1.ConsistencyPreference_MINIMIZE_LATENCY,
		openfgav1.ConsistencyPreference_HIGHER_CONSISTENCY,
	} {
		t.Run(consistency.String(), func(t *testing.T) {
			assert.Nil(t, store.Querier(consistency))
		})
	}
}
