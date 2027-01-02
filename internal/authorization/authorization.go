package authorization

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	openfgav1 "github.com/openfga/api/proto/openfga/v1"
	"github.com/openfga/openfga/pkg/storage"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

// maxChecksPerBatch is OpenFGA's server-side limit on checks in one BatchCheck.
// Exceeding it is rejected, so CanAll splits larger batches itself and callers
// never have to know the number. The 13-stack case in #220 is what found it.
const maxChecksPerBatch = 50

// readPageSize is how many stored tuples one eachTuple page asks for.
const readPageSize = 100

// checkTimeout is how long OpenFGA gets for one question or one batch, waiting
// for connections included. It is far past the milliseconds either needs, so
// that a busy or slow database makes a list slow rather than fail. A request has
// no deadline of its own, so without one a check that can't finish waits, with
// what it holds, for as long as its caller does. A query Postgres never answers
// outlives it: upstream runs its reads under a context without the cancel, so
// statement_timeout is the operator's backstop there.
const checkTimeout = 30 * time.Second

// Check is one question within CanAll: a relation on an object, for the subject
// the batch is about.
type Check struct {
	Relation Relation
	Object   Object
}

// Can answers one permission question.
//
// It answers only allowed or denied; every other outcome is an error, never a
// decision, so a dependency failure can never read as a grant.
//
//	alice may view stack one  → true, nil
//	alice may not view it     → false, nil
//	OpenFGA cannot answer     → false, error (never a decision)
//	no answer in checkTimeout → false, error
//	ctx carries a transaction → false, error (refuseInTransaction)
func (auth *Authorization) Can(ctx context.Context, subject string, relation Relation, object Object) (bool, error) {
	subjectID, err := questionSubject(ctx, subject)
	if err != nil {
		return false, err
	}
	if !relation.Valid() || !object.Valid() {
		return false, fmt.Errorf("%w: invalid authorization check", ErrInvalidInput)
	}
	response, err := answered(ctx, func(ctx context.Context) (*openfgav1.CheckResponse, error) {
		return auth.server.Check(ctx, &openfgav1.CheckRequest{
			StoreId:              auth.storeID,
			AuthorizationModelId: auth.modelID,
			TupleKey: &openfgav1.CheckRequestTupleKey{
				User:     subjectID.String(),
				Relation: relation.String(),
				Object:   object.String(),
			},
		})
	})
	if err != nil {
		return false, fmt.Errorf("check %s on %s: %w", relation, object, err)
	}
	// A nil response with a nil error is the in-process equivalent of the
	// absent "allowed" field the HTTP client used to guard against. It means
	// unknown, not denied.
	if response == nil {
		return false, fmt.Errorf("check %s on %s returned no response", relation, object)
	}
	return response.GetAllowed(), nil
}

// CanAll answers independent questions about one subject, preserving the
// caller's ordering. It splits the batch at maxChecksPerBatch, so a caller with
// more questions than OpenFGA accepts in one request never has to know.
//
//	 12 checks → 1 request,  12 answers in input order
//	 52 checks → 2 requests (50 + 2), 52 answers in input order  [#220]
//	  0 checks → nil, nil
//	OpenFGA cannot answer → nil, error, as for Can
func (auth *Authorization) CanAll(ctx context.Context, subject string, checks []Check) ([]bool, error) {
	if len(checks) == 0 {
		return nil, nil
	}
	subjectID, err := questionSubject(ctx, subject)
	if err != nil {
		return nil, err
	}

	results := make([]bool, len(checks))
	for start := 0; start < len(checks); start += maxChecksPerBatch {
		end := min(start+maxChecksPerBatch, len(checks))
		chunk := checks[start:end]

		items := make([]*openfgav1.BatchCheckItem, len(chunk))
		for index, check := range chunk {
			if !check.Relation.Valid() || !check.Object.Valid() {
				return nil, fmt.Errorf("%w: invalid authorization check", ErrInvalidInput)
			}
			items[index] = &openfgav1.BatchCheckItem{
				TupleKey: &openfgav1.CheckRequestTupleKey{
					User:     subjectID.String(),
					Relation: check.Relation.String(),
					Object:   check.Object.String(),
				},
				CorrelationId: strconv.Itoa(index),
			}
		}

		response, err := answered(ctx, func(ctx context.Context) (*openfgav1.BatchCheckResponse, error) {
			return auth.server.BatchCheck(ctx, &openfgav1.BatchCheckRequest{
				StoreId:              auth.storeID,
				AuthorizationModelId: auth.modelID,
				Checks:               items,
			})
		})
		if err != nil {
			return nil, fmt.Errorf("batch check: %w", err)
		}
		if len(response.GetResult()) != len(chunk) {
			return nil, fmt.Errorf("batch check returned %d results for %d checks", len(response.GetResult()), len(chunk))
		}

		// Driven by the input, not by ranging the response map: ranging would
		// let OpenFGA's answers land against the wrong questions.
		for index := range chunk {
			correlationID := strconv.Itoa(index)
			single, ok := response.GetResult()[correlationID]
			if !ok {
				return nil, fmt.Errorf("batch check result %q is missing", correlationID)
			}
			if errorResult := single.GetError(); errorResult != nil {
				return nil, fmt.Errorf("batch check result %q failed: %s", correlationID, errorResult.String())
			}
			results[start+index] = single.GetAllowed()
		}
	}
	return results, nil
}

// ListObjects answers which objects of objectType subject holds relation on:
// the id, without the type prefix, of every one Can would allow. It is for
// deciding what a list shows in one question instead of a Check per row
// (#1070); the rows it names are the ones to read.
//
// The answer is whole, or it is an error, never a list shorter than the truth.
// Upstream stops at its deadline or its cap and returns what it has, with no
// error, so both are off (serverOptions) and an answer that comes after its
// time is refused (answered): a short list read as the whole one would hide
// stacks the person may see, or show a capability as missing.
//
//	alice views one and two of three → {one, two}, nil
//	alice views nothing              → {}, nil
//	OpenFGA cannot answer            → nil, error (never a decision)
//	no answer in checkTimeout        → nil, error (never the part found so far)
//	ctx carries a transaction        → nil, error (refuseInTransaction)
func (auth *Authorization) ListObjects(ctx context.Context, subject string, relation Relation, objectType ObjectType) (map[string]struct{}, error) {
	subjectID, err := questionSubject(ctx, subject)
	if err != nil {
		return nil, err
	}
	if !relation.Valid() || !objectType.valid() {
		return nil, fmt.Errorf("%w: invalid authorization list", ErrInvalidInput)
	}
	response, err := answered(ctx, func(ctx context.Context) (*openfgav1.ListObjectsResponse, error) {
		return auth.server.ListObjects(ctx, &openfgav1.ListObjectsRequest{
			StoreId:              auth.storeID,
			AuthorizationModelId: auth.modelID,
			Type:                 string(objectType),
			Relation:             relation.String(),
			User:                 subjectID.String(),
		})
	})
	if err != nil {
		return nil, fmt.Errorf("list %s on every %s: %w", relation, objectType, err)
	}
	if response == nil {
		return nil, fmt.Errorf("list %s on every %s returned no response", relation, objectType)
	}
	// The answer names its objects "type:id". One of another type, or one that
	// isn't a canonical identifier, is an answer about something else, and the
	// list fails rather than quietly leaving it out, as ListGrants does with a
	// tuple it can't trust.
	ids := make(map[string]struct{}, len(response.GetObjects()))
	for _, named := range response.GetObjects() {
		namedType, id, _ := strings.Cut(named, ":")
		object, err := ObjectFromID(objectType, id)
		if ObjectType(namedType) != objectType || err != nil {
			return nil, fmt.Errorf("list %s on every %s: %q is not one", relation, objectType, named)
		}
		ids[object.ID()] = struct{}{}
	}
	return ids, nil
}

// questionSubject is what every question about a subject checks first: that it
// names one, and that it isn't asked inside a transaction.
func questionSubject(ctx context.Context, subject string) (Subject, error) {
	subjectID, err := SubjectFromOIDCSub(subject)
	if err != nil {
		return Subject{}, fmt.Errorf("%w: authorization subject: %w", ErrInvalidInput, err)
	}
	if err := refuseInTransaction(ctx); err != nil {
		return Subject{}, err
	}
	return subjectID, nil
}

// answered puts one question to OpenFGA with checkTimeout to answer in, and
// takes no answer once that time is up or the caller has gone. ListObjects
// answers a context that ends with the objects found so far and no error
// (openfga v1.23.0, pkg/server/commands/list_objects.go), and a short list read
// as the whole one would hide stacks; a check answers with an error of its own,
// and gives nothing up here.
func answered[Answer any](ctx context.Context, ask func(context.Context) (Answer, error)) (Answer, error) {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	answer, err := ask(ctx)
	if err == nil && ctx.Err() != nil {
		var none Answer
		return none, fmt.Errorf("answered after its time: %w", ctx.Err())
	}
	return answer, err
}

// refuseInTransaction refuses a check under a ctx that carries a transaction:
// check before opening one. A check's reads go to the pool, which that
// transaction and others like it may have emptied, and they wouldn't see what
// it has written: a role it just revoked would still count.
func refuseInTransaction(ctx context.Context) error {
	if _, inTx := TxFrom(ctx); inTx {
		return errors.New("authorization: a permission can't be checked inside a transaction")
	}
	return nil
}

// ListGrants returns every direct role assignment on one object, sorted by
// subject then relation, paging until OpenFGA stops returning a token.
//
// The read is filtered by object alone, so OpenFGA returns every tuple stored
// against it -- not only grants. Each one is classified by whether it could
// legitimately be there: a structural edge is real and not a grant the API
// manages, so it is skipped, while anything the model would never have let
// OpenFGA store means the store or the response cannot be trusted, and fails
// the call. See grantFromTuple.
//
//	[{alice, owner, one}]                      → [{alice, owner, one}]
//	[{platform:openplan, parent, one}]         → []            (structural)
//	[{alice, can_view, one}]                   → error         (unstorable)
//	[{platform:openplan, owner, one}]          → error         (unstorable)
//	[{alice, owner, one}, {bob, viewer, one}]  → both, sorted by subject
//	[{alice, owner, other}]                    → error         (wrong object)
func (auth *Authorization) ListGrants(ctx context.Context, object Object) ([]Grant, error) {
	if !object.Valid() {
		return nil, fmt.Errorf("%w: invalid grants object", ErrInvalidInput)
	}

	var grants []Grant
	seenGrants := map[string]struct{}{}
	err := auth.eachTuple(ctx, &openfgav1.ReadRequestTupleKey{Object: object.String()}, func(key *openfgav1.TupleKey) error {
		grant, err := grantFromTuple(key, object)
		if errors.Is(err, errNotAGrant) {
			return nil
		}
		if err != nil {
			return err
		}
		seen := grant.Subject().String() + "\x00" + grant.Relation().String()
		if _, duplicate := seenGrants[seen]; duplicate {
			return errors.New("duplicate grant")
		}
		seenGrants[seen] = struct{}{}
		grants = append(grants, grant)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read grants on %s: %w", object, err)
	}

	sort.Slice(grants, func(i, j int) bool {
		if grants[i].Subject().String() != grants[j].Subject().String() {
			return grants[i].Subject().String() < grants[j].Subject().String()
		}
		return grants[i].Relation().String() < grants[j].Relation().String()
	})
	return grants, nil
}

// eachTuple calls visit with every stored tuple filter matches, grants or not,
// reading pages until OpenFGA stops returning a token.
func (auth *Authorization) eachTuple(ctx context.Context, filter *openfgav1.ReadRequestTupleKey, visit func(*openfgav1.TupleKey) error) error {
	return eachPage(errors.New("repeated continuation token"), func(token string) (string, error) {
		response, err := auth.server.Read(ctx, &openfgav1.ReadRequest{
			StoreId:           auth.storeID,
			TupleKey:          filter,
			PageSize:          wrapperspb.Int32(readPageSize),
			ContinuationToken: token,
		})
		if err != nil {
			return "", err
		}
		for _, stored := range response.GetTuples() {
			if err := visit(stored.GetKey()); err != nil {
				return "", err
			}
		}
		return response.GetContinuationToken(), nil
	})
}

// Grant adds direct role assignments.
//
// Under a context carrying a transaction the write lands in it, so the grant
// commits with whatever domain change caused it. There is nothing to confirm
// afterwards: it lands, or the caller's transaction is rolled back.
//
//	Grant(ctx, owner, parent) → both, or neither
//	Grant(ctx)                → ErrInvalidInput
//	the same grant twice      → ErrInvalidInput (OpenFGA rejects duplicates)
func (auth *Authorization) Grant(ctx context.Context, grants ...Grant) error {
	keys, err := writeKeys(grants)
	if err != nil {
		return err
	}
	if _, err := auth.server.Write(ctx, &openfgav1.WriteRequest{
		StoreId:              auth.storeID,
		AuthorizationModelId: auth.modelID,
		Writes:               &openfgav1.WriteRequestWrites{TupleKeys: keys},
	}); err != nil {
		return fmt.Errorf("grant: %w", err)
	}
	return nil
}

// ensureAttempts is how often Ensure tries one write: enough for ten replicas
// that start at the same moment to each lose to every other.
const ensureAttempts = 10

// Ensure adds the grants that aren't there yet, however many there are. It is
// for what must hold at start, so it takes several writes and is not all or
// nothing: run again, it adds the rest.
//
//	Ensure(ctx, one)       → one is there
//	Ensure(ctx, one, two)  → two is added beside it
func (auth *Authorization) Ensure(ctx context.Context, grants ...Grant) error {
	keys, err := writeKeys(grants)
	if err != nil {
		return err
	}
	for chunk := range slices.Chunk(keys, storage.DefaultMaxTuplesPerWrite) {
		// OpenFGA skips the grants it finds, but not one that another replica,
		// starting alongside, adds between its look and its write. That write
		// fails, and the next look finds the grant.
		for attempt := 1; ; attempt++ {
			_, err := auth.server.Write(ctx, &openfgav1.WriteRequest{
				StoreId:              auth.storeID,
				AuthorizationModelId: auth.modelID,
				Writes:               &openfgav1.WriteRequestWrites{TupleKeys: chunk, OnDuplicate: "ignore"},
			})
			if err == nil {
				break
			}
			if attempt == ensureAttempts {
				return fmt.Errorf("ensure: %w", err)
			}
		}
	}
	return nil
}

// Revoke removes direct role assignments, the mirror of Grant.
func (auth *Authorization) Revoke(ctx context.Context, grants ...Grant) error {
	keys, err := deleteKeys(grants)
	if err != nil {
		return err
	}
	if _, err := auth.server.Write(ctx, &openfgav1.WriteRequest{
		StoreId:              auth.storeID,
		AuthorizationModelId: auth.modelID,
		Deletes:              &openfgav1.WriteRequestDeletes{TupleKeys: keys},
	}); err != nil {
		return fmt.Errorf("revoke: %w", err)
	}
	return nil
}

// RevokeAll removes every tuple stored against object: the grants on it, and
// the structural edges Revoke can't name, such as the parent edge that lets
// platform roles reach a stack. A stack's members lose what they were given as
// a group, their place in the catalog. It is for an object that is going away,
// so nobody can reach what is left of it, and belongs in the transaction that
// removes the object. A tuple the model couldn't have stored goes too: here
// there is no answer to get wrong by trusting it.
//
//	alice owns stack one, and it has its parent edge → neither is left
//	the catalog names stack one's members            → it no longer does
//	nothing is stored on it                          → nil
func (auth *Authorization) RevokeAll(ctx context.Context, object Object) error {
	if !object.Valid() {
		return fmt.Errorf("%w: invalid object to revoke", ErrInvalidInput)
	}
	filters := []*openfgav1.ReadRequestTupleKey{{Object: object.String()}}
	if members, err := StackMembers(object); err == nil {
		filters = append(filters, &openfgav1.ReadRequestTupleKey{User: members.String(), Object: string(TypeCatalog) + ":"})
	}
	// Read to the end before the first delete: a page's token is a position
	// among the tuples, which deleting some would move.
	var keys []*openfgav1.TupleKeyWithoutCondition
	for _, filter := range filters {
		if err := auth.eachTuple(ctx, filter, func(key *openfgav1.TupleKey) error {
			keys = append(keys, withoutCondition(key))
			return nil
		}); err != nil {
			return fmt.Errorf("read tuples on %s: %w", object, err)
		}
	}
	for chunk := range slices.Chunk(keys, storage.DefaultMaxTuplesPerWrite) {
		if _, err := auth.server.Write(ctx, &openfgav1.WriteRequest{
			StoreId:              auth.storeID,
			AuthorizationModelId: auth.modelID,
			Deletes:              &openfgav1.WriteRequestDeletes{TupleKeys: chunk},
		}); err != nil {
			return fmt.Errorf("revoke everything on %s: %w", object, err)
		}
	}
	return nil
}

// validGrants re-checks a mutation at the provider boundary. The rule added
// here is OpenFGA's, not the domain's: a request carrying the same tuple twice
// is rejected by the server, so it is caught before the round trip.
func validGrants(grants []Grant) error {
	if len(grants) == 0 {
		return fmt.Errorf("%w: relationship mutation is empty", ErrInvalidInput)
	}
	seen := make(map[string]struct{}, len(grants))
	for _, grant := range grants {
		if !grant.Valid() {
			return fmt.Errorf("%w: invalid relationship mutation grant", ErrInvalidInput)
		}
		key := grant.Subject().String() + "\x00" + grant.Relation().String() + "\x00" + grant.Object().String()
		if _, duplicate := seen[key]; duplicate {
			return fmt.Errorf("%w: duplicate relationship mutation grant", ErrInvalidInput)
		}
		seen[key] = struct{}{}
	}
	return nil
}

// writeKeys renders grants as the tuple keys a write takes.
func writeKeys(grants []Grant) ([]*openfgav1.TupleKey, error) {
	if err := validGrants(grants); err != nil {
		return nil, err
	}
	keys := make([]*openfgav1.TupleKey, len(grants))
	for index, grant := range grants {
		keys[index] = &openfgav1.TupleKey{
			User:     grant.Subject().String(),
			Relation: grant.Relation().String(),
			Object:   grant.Object().String(),
		}
	}
	return keys, nil
}

// deleteKeys renders grants as the tuple keys a delete takes. Deletes carry a
// different type from writes -- no condition slot -- hence two renderers.
func deleteKeys(grants []Grant) ([]*openfgav1.TupleKeyWithoutCondition, error) {
	if err := validGrants(grants); err != nil {
		return nil, err
	}
	keys := make([]*openfgav1.TupleKeyWithoutCondition, len(grants))
	for index, grant := range grants {
		keys[index] = &openfgav1.TupleKeyWithoutCondition{
			User:     grant.Subject().String(),
			Relation: grant.Relation().String(),
			Object:   grant.Object().String(),
		}
	}
	return keys, nil
}

// A read filtered only by object returns every tuple stored against it, and not
// all of them are grants. These sentinels separate the two reasons one cannot
// become a Grant, because callers must treat them differently.
var (
	// errNotAGrant reports a tuple that legitimately exists and that the grant
	// API neither writes nor lists: a structural edge, the stack's parent.
	// "Who holds a role here" still has a correct and complete answer with one
	// present, so a lister skips it.
	errNotAGrant = errors.New("tuple is not a grant")
	// errMalformedTuple reports a tuple that could not be trusted at all: no
	// key, an object other than the one asked about, a subject that does not
	// survive canonicalization, or a tuple the model would never let OpenFGA
	// store. There is no safe answer when the provider returns one, so a
	// lister fails closed rather than returning a shortened list that looks
	// ordinary.
	errMalformedTuple = errors.New("tuple is malformed")
)

// grantFromTuple converts one stored tuple into a Grant, classifying anything
// that is not one as either not-a-grant or malformed.
//
//	{user:alice, owner, stack:abc}, stack:abc         → Grant{…}, nil
//	{platform:openplan, parent, stack:abc}, stack:abc → errNotAGrant       (structural edge)
//	{platform:openplan, owner, stack:abc}, stack:abc  → errMalformedTuple  (owner takes users)
//	{user:alice, can_view, stack:abc}, stack:abc      → errMalformedTuple  (derived; unstorable)
//	{user:alice, nonsense, stack:abc}, stack:abc      → errMalformedTuple  (unknown; unstorable)
//	{user:alice, owner, stack:other}, stack:abc       → errMalformedTuple  (wrong object)
//	{user:al#ce, owner, stack:abc}, stack:abc         → errMalformedTuple  (unparseable subject)
//	{user:alice, owner, stack:abc, cond}, stack:abc   → errMalformedTuple  (conditioned)
//	nil, stack:abc                                    → errMalformedTuple
func grantFromTuple(key *openfgav1.TupleKey, requestedObject Object) (Grant, error) {
	if key == nil {
		return Grant{}, fmt.Errorf("%w: missing key", errMalformedTuple)
	}
	// A tuple for another object is an integrity failure, not a filtering
	// question: we asked about one object and the provider answered about a
	// different one. It must never be quietly dropped.
	if key.GetObject() != requestedObject.String() {
		return Grant{}, fmt.Errorf("%w: object is not the one requested", errMalformedTuple)
	}
	// The subject must be a plain "type:id", as openplan writes it. A userset,
	// a wildcard or a second prefix is refused by newIdentifier's own rules.
	subjectType, subjectID, _ := strings.Cut(key.GetUser(), ":")
	ident, err := newIdentifier(ObjectType(subjectType), subjectID)
	if err != nil {
		return Grant{}, fmt.Errorf("%w: subject is not canonical", errMalformedTuple)
	}
	subject := Subject{identifier: ident}
	// Storability, against the model itself, is what separates a tuple that
	// can legitimately sit on the object from one that cannot. OpenFGA refuses
	// to write a derived relation, an unknown one, or a subject type the
	// relation does not take, so being handed one means the store is corrupt
	// or not the one we think it is, and the listing fails rather than
	// quietly shortening the answer.
	relation, err := NewRelation(key.GetRelation())
	if err != nil || !storable(subject.Type(), relation, requestedObject.Type()) {
		return Grant{}, fmt.Errorf("%w: the model cannot store %q on %s for a %s", errMalformedTuple, key.GetRelation(), requestedObject.Type(), subjectType)
	}
	// The model declares no conditions, so OpenFGA would not have stored a
	// conditioned tuple either, and a Grant has no way to carry one: listing
	// it would show conditional access as unconditional.
	if key.GetCondition().GetName() != "" {
		return Grant{}, fmt.Errorf("%w: tuple carries condition %q", errMalformedTuple, key.GetCondition().GetName())
	}
	if relation.Structural() {
		return Grant{}, fmt.Errorf("%w: relation %q is structural", errNotAGrant, key.GetRelation())
	}
	grant, err := NewGrant(subject, requestedObject, relation)
	if err != nil {
		return Grant{}, fmt.Errorf("%w: %w", errMalformedTuple, err)
	}
	return grant, nil
}

// storable reports whether the repository's model lets OpenFGA store relation
// on an object of objectType for a subject of subjectType: the relation is
// declared on objectType and takes subjectType itself, not a userset or a
// wildcard of it, among its direct types.
//
//	storable(user, owner, stack)       → true
//	storable(platform, parent, stack)  → true
//	storable(user, admin, stack)       → false  (stack declares no admin)
//	storable(platform, owner, stack)   → false  (owner takes users only)
//	storable(user, can_view, stack)    → false  (derived: no direct types)
func storable(subjectType ObjectType, relation Relation, objectType ObjectType) bool {
	model, err := authorizationModel()
	if err != nil {
		return false
	}
	for _, definition := range model.GetTypeDefinitions() {
		if definition.GetType() != string(objectType) {
			continue
		}
		for _, direct := range definition.GetMetadata().GetRelations()[relation.String()].GetDirectlyRelatedUserTypes() {
			if direct.GetType() == string(subjectType) && direct.GetRelationOrWildcard() == nil {
				return true
			}
		}
	}
	return false
}
