package simulation

import (
	"context"
	"errors"
)

// Client is one cooperative actor. Invoke and Return can delegate to a
// recorder. Stop ends only the local wait (context.Canceled or
// context.DeadlineExceeded); it is not a return from the remote operation.
// Crash discards volatile actor state. Restart recovers from actor-owned
// durable state and may select a new client identity for future invocations.
type Client[Q, R any] interface {
	Invoke(Q) uint64
	Return(uint64, R) error
	Stop(uint64, error) error
	Crash() error
	Restart() error
}

// Route specifies virtual durations, not wall time. The zero route delivers
// once without faults. Positive timers start at invocation. Duplicate queues
// a second independently schedulable request with the same call ID and route.
// Reordering follows from delays and Run's choice among ready actions.
type Route struct {
	RequestDelay, ReplyDelay                 int64
	DeadlineAfter, CancelAfter               int64
	DropRequest, DropReply, Duplicate, Stale bool
}

// Network connects one client actor to a request handler for one run. The
// scheduler, not the actor, owns packets in flight. Handle is called once per
// delivered copy, even after the caller has stopped waiting. For stale reads
// the handler must select an earlier committed value or return an error.
// Application outcomes such as a conflict are replies, not execution errors.
// Keep the endpoints fixed during a run and use immutable requests and replies.
type Network[Q, R any] struct {
	Client Client[Q, R]
	Handle func(now int64, request Q, stale bool) (R, error)

	epoch uint64
	down  bool
}

// Crash takes the client offline and schedules its restart after downtime.
// Outstanding calls stay pending; neither their packets nor the remote state
// are reset. A second crash or a send while offline is a scenario error.
func (n *Network[Q, R]) Crash(id string, at, downtime int64) Action {
	return Action{ID: "crash/" + id, At: at, Fault: true, Do: func(now int64) ([]Action, error) {
		if id == "" || n.Client == nil || downtime < 0 || n.down {
			return nil, errors.New("simulation: crash requires an ID, a running client and nonnegative downtime")
		}
		if err := n.Client.Crash(); err != nil {
			return nil, err
		}
		n.epoch++
		n.down = true
		return []Action{{ID: "restart/" + id, At: now + downtime, Do: func(int64) ([]Action, error) {
			if err := n.Client.Restart(); err != nil {
				return nil, err
			}
			n.down = false
			return nil, nil
		}}}, nil
	}}
}

// Send starts a call when selected. Use a distinct stable ID for each send,
// including retries. A lost packet leaves the call pending. Only the first
// delivered reply to a live wait reaches Client.Return.
func (n *Network[Q, R]) Send(id string, at int64, request Q, route Route) Action {
	return Action{ID: "send/" + id, At: at, Do: func(now int64) ([]Action, error) {
		if id == "" || n.Client == nil || n.Handle == nil || n.down {
			return nil, errors.New("simulation: send requires an ID, a running client and a handler")
		}
		if min(route.RequestDelay, route.ReplyDelay, route.DeadlineAfter, route.CancelAfter) < 0 {
			return nil, errors.New("simulation: negative route duration")
		}
		x := &exchange[Q, R]{net: n, id: id, request: request, route: route, epoch: n.epoch, call: n.Client.Invoke(request)}
		arrival := now + route.RequestDelay
		out := []Action{x.deliver(arrival, false)}
		if route.Duplicate {
			out = append(out, x.deliver(arrival, true))
		}
		if route.DeadlineAfter > 0 {
			out = append(out, x.stop("deadline/", now+route.DeadlineAfter, context.DeadlineExceeded))
		}
		if route.CancelAfter > 0 {
			out = append(out, x.stop("cancel/", now+route.CancelAfter, context.Canceled))
		}
		return out, nil
	}}
}

// A wait belongs to the invoking incarnation, not to any one packet. Old
// packets cannot complete a new wait even if the actor reuses a call ID.
type exchange[Q, R any] struct {
	net         *Network[Q, R]
	id          string
	request     Q
	route       Route
	epoch, call uint64
	done        bool
}

func (x *exchange[Q, R]) claim() bool {
	if x.done || x.net.epoch != x.epoch {
		return false
	}
	x.done = true
	return true
}

func (x *exchange[Q, R]) stop(event string, at int64, cause error) Action {
	return Action{ID: event + x.id, At: at, Fault: true, Do: func(int64) ([]Action, error) {
		if x.claim() {
			return nil, x.net.Client.Stop(x.call, cause)
		}
		return nil, nil
	}}
}

func (x *exchange[Q, R]) deliver(at int64, duplicate bool) Action {
	r := x.route
	request, reply := "request/", "reply/"
	if r.DropRequest {
		request = "drop-request/"
	} else if r.Stale {
		request = "stale-read/"
	}
	if r.DropReply {
		reply = "drop-reply/"
	}
	if duplicate {
		request, reply = "copy-"+request, "copy-"+reply
	}
	fault := duplicate || r.DropRequest || r.Stale || r.RequestDelay > 0
	return Action{ID: request + x.id, At: at, Fault: fault, Do: func(now int64) ([]Action, error) {
		if r.DropRequest {
			return nil, nil
		}
		value, err := x.net.Handle(now, x.request, r.Stale)
		if err != nil {
			return nil, err
		}
		return []Action{{ID: reply + x.id, At: now + r.ReplyDelay, Fault: r.DropReply || r.ReplyDelay > 0, Do: func(int64) ([]Action, error) {
			if !r.DropReply && x.claim() {
				return nil, x.net.Client.Return(x.call, value)
			}
			return nil, nil
		}}}, nil
	}}
}
