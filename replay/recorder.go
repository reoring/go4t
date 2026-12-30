package replay

import (
	"fmt"
	"sync"

	"github.com/reoring/go4t/verify/linear"
)

// Recorder observes call boundaries in one order shared by all clients. Its
// zero value is ready for concurrent use. Do not copy it after first use.
// Inputs and replies are copied by value; any data they reference must stay
// immutable. Record only values suitable for inclusion in a history.
type Recorder[Op, Reply any] struct {
	mu      sync.Mutex
	ordinal uint64
	calls   []recordedCall[Op, Reply]
}

type recordedCall[Op, Reply any] struct {
	client, invoke uint64
	input          Op
	response       recordedResponse[Reply]
}

type recordedResponse[Reply any] struct {
	at     uint64
	output Reply
}

// Invoke records the start of a call and returns its unique ID. Even calls
// from the same client may overlap. Leave a call pending if no reply is seen.
func (r *Recorder[Op, Reply]) Invoke(client uint64, input Op) uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ordinal++
	r.calls = append(r.calls, recordedCall[Op, Reply]{client: client, invoke: r.ordinal, input: input})
	return uint64(len(r.calls))
}

// Return records an observed reply. An unknown or already completed ID is
// rejected without changing the history.
func (r *Recorder[Op, Reply]) Return(id uint64, output Reply) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if id == 0 || id > uint64(len(r.calls)) {
		return fmt.Errorf("unknown call ID %d", id)
	}
	c := &r.calls[id-1]
	if c.response.at != 0 {
		return fmt.Errorf("call ID %d already returned", id)
	}
	r.ordinal++
	c.response = recordedResponse[Reply]{at: r.ordinal, output: output}
	return nil
}

// History returns an owned snapshot in invocation order, including pending
// calls. The slice and its Return and Output pointers are private to the caller.
func (r *Recorder[Op, Reply]) History() []linear.Call[Op, Reply] {
	r.mu.Lock()
	defer r.mu.Unlock()
	h := make([]linear.Call[Op, Reply], len(r.calls))
	// Every ordinal beyond the invocation count accounts for one response.
	responses := make([]recordedResponse[Reply], r.ordinal-uint64(len(h)))
	for i := range r.calls {
		c := &r.calls[i]
		h[i] = linear.Call[Op, Reply]{ID: uint64(i + 1), Client: c.client, Invoke: c.invoke, Input: c.input}
		if c.response.at != 0 {
			responses[0] = c.response
			h[i].Return, h[i].Output = &responses[0].at, &responses[0].output
			responses = responses[1:]
		}
	}
	return h
}
