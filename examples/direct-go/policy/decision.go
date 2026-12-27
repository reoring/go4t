// Package policy has no runtime dependency on go4t.
package policy

//go4t:verify
func canPublish(ready, revoked, confirmed bool) bool {
	if revoked || !ready {
		return false
	}
	return confirmed
}
