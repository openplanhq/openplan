package postgres

// ApplyMigration applies one migration by its SQL, so a test can apply one the
// repository doesn't have.
var ApplyMigration = applyMigration
