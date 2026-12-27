// Package legacy provides a sealed sum whose marker is private to this package.
package legacy

type Command interface{ isCommand() }
type Stop struct{}
type Retry struct {
	Count int64
	Ready bool
}

func (Stop) isCommand()  {}
func (Retry) isCommand() {}
