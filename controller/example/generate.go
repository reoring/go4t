// Package example specializes the OwnedConfigMap and WebApplication recipes.
package example

//go:generate go run github.com/reoring/go4t/cmd/go4t controller ./policies/message/policy.gt -o ./message
//go:generate go run github.com/reoring/go4t/cmd/go4t controller ./policies/other/policy.gt -o ./other
//go:generate go run github.com/reoring/go4t/cmd/go4t controller ./policies/web/policy.gt -o ./web
