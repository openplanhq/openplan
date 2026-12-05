// Package workloadidentity makes openplan an OIDC issuer for template runs.
//
// Instead of a long-lived cloud key, a run gets a short-lived token openplan
// signs, naming the install and phase it was minted for; a cloud told once to
// trust openplan's published keys swaps it for temporary credentials of a role
// whose trust policy names that install and phase. The cloud verifies the
// token against the discovery document and key set this package builds.
//
// The private signing key never leaves the api process: tokens are minted on
// the control plane and reach the executor only sealed to a run's key, like
// every other run secret.
package workloadidentity
