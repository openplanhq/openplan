package authorization

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	openfgav1 "github.com/openfga/api/proto/openfga/v1"
	"github.com/openfga/openfga/pkg/storage"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/vishu42/openplan/internal/strval"
)

// bootstrapPageSize is how many stores or models one reconcile page asks for.
const bootstrapPageSize = 100

// bootstrap resolves the store and authorization model this process will use,
// creating either only when it is absent.
//
// The refusals here are the point, and each one exists because the alternative
// is to silently decide something nobody chose:
//
//   - two stores with the configured name is ambiguous, and picking one decides
//     which tuples count;
//
//   - two stored models matching the repository's is ambiguous the same way;
//
//   - a matching model is adopted rather than rewritten, so a restart does not
//     mint a new model id that existing tuples were never written against;
//
//   - an id the server returns that isn't strval.SafeOpaque is refused: an id
//     it cannot trust is one it must not pin the process to.
//
//     no store        → create one, write the model
//     store, no match → adopt the store, write a new model version
//     store + match   → adopt both, write nothing
//     two stores      → error
//     two matches     → error
func (auth *Authorization) bootstrap(ctx context.Context, storeName string) error {
	desired, err := desiredModel()
	if err != nil {
		return err
	}

	storeID, err := auth.findStore(ctx, storeName)
	if err != nil {
		return err
	}
	if storeID == "" {
		if storeID, err = auth.createStore(ctx, storeName); err != nil {
			return err
		}
	}
	auth.storeID = storeID
	if err := auth.dropRoot(ctx); err != nil {
		return err
	}

	modelID, err := auth.findModel(ctx, storeID, desired)
	if err != nil {
		return err
	}
	if modelID == "" {
		if modelID, err = auth.writeModel(ctx, storeID, desired); err != nil {
			return err
		}
	}
	auth.modelID = modelID
	return nil
}

// adopt resolves the store and model as bootstrap does, and refuses where
// bootstrap would create one: see Open.
func (auth *Authorization) adopt(ctx context.Context, storeName string) error {
	desired, err := desiredModel()
	if err != nil {
		return err
	}
	storeID, err := auth.findStore(ctx, storeName)
	if err != nil {
		return err
	}
	if storeID == "" {
		return fmt.Errorf("%w called %s: check OPENFGA_STORE_NAME", ErrNoStore, storeName)
	}
	modelID, err := auth.findModel(ctx, storeID, desired)
	if err != nil {
		return err
	}
	if modelID == "" {
		return ErrOtherVersion
	}
	auth.storeID, auth.modelID = storeID, modelID
	return auth.dropRoot(ctx)
}

// dropRoot removes the root role, which openplan had up to v0.5.0, from
// everyone who still holds it, and logs who: nothing else records that. It
// comes before the model without root is stored, because ListGrants refuses a
// record of a relation it doesn't know, and with it Access, every platform
// role change and make-admin would fail.
//
// It runs at every start, since going back to an older release writes the
// records again. Installs upgrade one release at a time, so it can go a
// release or two after the first without root.
func (auth *Authorization) dropRoot(ctx context.Context) error {
	var roots []*openfgav1.TupleKeyWithoutCondition
	if err := auth.eachTuple(ctx, &openfgav1.ReadRequestTupleKey{Object: Platform.String(), Relation: "root"}, func(key *openfgav1.TupleKey) error {
		roots = append(roots, withoutCondition(key))
		return nil
	}); err != nil {
		return fmt.Errorf("authorization: read root records: %w", err)
	}
	// Before the delete: a name logged twice after a failed one is better than
	// none.
	for _, root := range roots {
		slog.WarnContext(ctx, fmt.Sprintf(`%[1]s was root. openplan has no root role any more, so that role is removed. If they should be an admin and aren't, run "openplan-api make-admin %[1]s" inside the api container.`, strings.TrimPrefix(root.GetUser(), string(TypeUser)+":")))
	}
	for chunk := range slices.Chunk(roots, storage.DefaultMaxTuplesPerWrite) {
		if _, err := auth.server.Write(ctx, &openfgav1.WriteRequest{
			StoreId: auth.storeID,
			// Another api starting beside this one may have been first.
			Deletes: &openfgav1.WriteRequestDeletes{TupleKeys: chunk, OnMissing: "ignore"},
		}); err != nil {
			return fmt.Errorf("authorization: remove root records: %w", err)
		}
	}
	return nil
}

func withoutCondition(key *openfgav1.TupleKey) *openfgav1.TupleKeyWithoutCondition {
	return &openfgav1.TupleKeyWithoutCondition{User: key.GetUser(), Relation: key.GetRelation(), Object: key.GetObject()}
}

// findStore is the id of the single store with this name, or "" when there is
// none.
func (auth *Authorization) findStore(ctx context.Context, storeName string) (string, error) {
	var matches []string
	err := eachPage(errors.New("authorization: list stores repeated a continuation token"), func(token string) (string, error) {
		response, err := auth.server.ListStores(ctx, &openfgav1.ListStoresRequest{
			PageSize:          wrapperspb.Int32(bootstrapPageSize),
			ContinuationToken: token,
		})
		if err != nil {
			return "", fmt.Errorf("authorization: list stores: %w", err)
		}
		for _, store := range response.GetStores() {
			if store.GetName() == storeName {
				if !strval.SafeOpaque(store.GetId()) {
					return "", fmt.Errorf("authorization: store %q has an unsafe id", storeName)
				}
				matches = append(matches, store.GetId())
			}
		}
		return response.GetContinuationToken(), nil
	})
	if err != nil {
		return "", err
	}

	if len(matches) > 1 {
		return "", fmt.Errorf("authorization: found %d stores named %q; bootstrap requires one", len(matches), storeName)
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	return "", nil
}

func (auth *Authorization) createStore(ctx context.Context, storeName string) (string, error) {
	created, err := auth.server.CreateStore(ctx, &openfgav1.CreateStoreRequest{Name: storeName})
	if err != nil {
		return "", fmt.Errorf("authorization: create store %q: %w", storeName, err)
	}
	if !strval.SafeOpaque(created.GetId()) {
		return "", fmt.Errorf("authorization: created store %q has an unsafe id", storeName)
	}
	return created.GetId(), nil
}

// findModel is the id of the stored model that matches the repository's, or ""
// when none does.
func (auth *Authorization) findModel(ctx context.Context, storeID string, desired *openfgav1.AuthorizationModel) (string, error) {
	var matches []string
	err := eachPage(errors.New("authorization: list models repeated a continuation token"), func(token string) (string, error) {
		response, err := auth.server.ReadAuthorizationModels(ctx, &openfgav1.ReadAuthorizationModelsRequest{
			StoreId:           storeID,
			PageSize:          wrapperspb.Int32(bootstrapPageSize),
			ContinuationToken: token,
		})
		if err != nil {
			return "", fmt.Errorf("authorization: list models: %w", err)
		}
		for _, message := range response.GetAuthorizationModels() {
			if modelsEqual(desired, message) {
				if !strval.SafeOpaque(message.GetId()) {
					return "", fmt.Errorf("authorization: matching model in store %q has an unsafe id", storeID)
				}
				matches = append(matches, message.GetId())
			}
		}
		return response.GetContinuationToken(), nil
	})
	if err != nil {
		return "", err
	}

	if len(matches) > 1 {
		return "", fmt.Errorf("authorization: found %d models matching the repository model in store %q; selection is ambiguous", len(matches), storeID)
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	return "", nil
}

func (auth *Authorization) writeModel(ctx context.Context, storeID string, desired *openfgav1.AuthorizationModel) (string, error) {
	written, err := auth.server.WriteAuthorizationModel(ctx, writeModelRequest(storeID, desired))
	if err != nil {
		return "", fmt.Errorf("authorization: write model in store %q: %w", storeID, err)
	}
	if !strval.SafeOpaque(written.GetAuthorizationModelId()) {
		return "", fmt.Errorf("authorization: written model has an unsafe id")
	}
	return written.GetAuthorizationModelId(), nil
}

// eachPage calls page with each continuation token, starting from none, until
// it hands back none. A provider that keeps handing back the same token would
// loop here forever, so a repeat fails with repeated rather than reading more
// pages.
func eachPage(repeated error, page func(token string) (next string, err error)) error {
	seen := map[string]bool{}
	token := ""
	for {
		next, err := page(token)
		if err != nil {
			return err
		}
		if next == "" {
			return nil
		}
		if seen[next] {
			return repeated
		}
		seen[next] = true
		token = next
	}
}

// modelFromProto converts a stored model into the comparable shape.
//
// Both directions go through protojson because AuthorizationModel is defined by
// the same JSON wire format the protobuf marshals to, so there is one encoding
// to agree on rather than a hand-written field mapping to drift.
// writeModelRequest renders the repository model as a write request. The id is
// not carried over: ids are the server's to mint, and sending one is
// meaningless.
func writeModelRequest(storeID string, model *openfgav1.AuthorizationModel) *openfgav1.WriteAuthorizationModelRequest {
	return &openfgav1.WriteAuthorizationModelRequest{
		StoreId:         storeID,
		SchemaVersion:   model.GetSchemaVersion(),
		TypeDefinitions: model.GetTypeDefinitions(),
		Conditions:      model.GetConditions(),
	}
}
