// Package example specializes OwnedConfigMap for two namespaced APIs.
package example

//go:generate go run github.com/reoring/go4t/cmd/go4t controller ./policies/message/policy.gt -o ./message
//go:generate go run github.com/reoring/go4t/cmd/go4t controller ./policies/other/policy.gt -o ./other
