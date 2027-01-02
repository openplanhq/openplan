package postgres

// ApplyMigration applies one migration by its SQL, so a test can apply one the
// repository doesn't have.
var ApplyMigration = applyMigration

// StacksPageQuery is the statement ListStacksPage runs, for a test to explain
// it as the planner would run it.
var StacksPageQuery = stacksPageQuery

// VisibleLookupLimit is the size of a visible set above which the lists take
// their other shape, so a test of that shape can check its set is above it.
const VisibleLookupLimit = visibleLookupLimit
