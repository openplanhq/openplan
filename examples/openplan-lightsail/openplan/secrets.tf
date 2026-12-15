# Every secret openplan runs with is generated here and written to the
# server's /opt/openplan/.env (deploy.tf), so an apply needs none from you but
# the GitHub OAuth App's. They're all in this module's Terraform state too:
# whoever can read the state bucket can read them.

# No special characters: these end up inside URLs (POSTGRES_URL, VALKEY_URL),
# a Valkey password is also one word of an ACL rule, and .env doesn't quote.
resource "random_password" "db" {
  for_each = toset(["postgres", "openplan", "dex", "temporal"])

  length  = 32
  special = false
}

resource "random_password" "valkey" {
  for_each = toset(["api", "executor"])

  length  = 32
  special = false
}

resource "random_password" "oidc_client_secret" {
  length  = 40
  special = false
}

# 32-byte keys, hex-encoded, the form the api expects. Losing the credential
# key makes every credential stored in openplan unreadable, so this resource
# must never be replaced on a live install; the state bucket's versions are
# its backup.
resource "random_id" "credential_key" {
  byte_length = 32
}

resource "random_id" "session_key" {
  byte_length = 32
}
