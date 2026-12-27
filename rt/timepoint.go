package rt

import "time"

// Keep the entire time.Time, including its location and any monotonic reading.
func TimeBefore(a, b any) any { return a.(time.Time).Before(b.(time.Time)) }
func TimeIsZero(a any) any    { return a.(time.Time).IsZero() }
func TimeAdd(a, nanos any) any {
	return a.(time.Time).Add(time.Duration(nanos.(int64)))
}
