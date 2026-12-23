//go:build integration

package handler

// ShareBeforeConsentRecord lets the router proof (the external test package
// handler_test) seed a share attempt from before the consent record existed
// with the one helper that the public-collective proof already uses, so the
// two proofs cannot seed that row two ways.
var ShareBeforeConsentRecord = shareBeforeConsentRecord
