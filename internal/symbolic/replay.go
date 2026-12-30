package symbolic

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"path/filepath"
	"slices"

	"github.com/reoring/go4t/codegen"
	"github.com/reoring/go4t/internal/driver"
)

var (
	errReplaySchema = errors.New("INCONSISTENT_EVIDENCE: replay mirror does not match the checked model")
	errReplayBuild  = errors.New("cannot build symbolic replay driver")
	errReplayRun    = errors.New("cannot execute symbolic replay driver")
	errReplayData   = errors.New("INCONSISTENT_EVIDENCE: invalid concrete replay response")
)

type detailReplayer struct {
	module     *driver.Module
	events     int
	restricted bool
	initial    []int64
	domains    []int64 // exclusive upper bounds; zero means any signed Int
}

// OpenReplay builds the original program once. Each word starts from initial.
func (m *Model) OpenReplay(ctx context.Context) (Replayer, error) {
	return newReplayer(ctx, m)
}

func newReplayer(ctx context.Context, m *Model) (result Replayer, err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	module, err := driver.PrepareBuildModule("")
	if err != nil {
		return nil, errReplayBuild
	}
	defer func() {
		if result == nil {
			module.Close()
		}
	}()
	if module.CheckForeign(m.Program) != nil {
		return nil, errReplaySchema
	}
	pkg, err := codegen.GeneratePackage(m.Program, "candidate", module.Dir, codegen.Options{})
	if err != nil {
		return nil, errReplayBuild
	}
	source, domains, err := replayDriver(m, pkg.Exports)
	if err != nil {
		return nil, err
	}
	if err = module.WritePackage("candidate", pkg.Sources); err == nil {
		err = module.Build(ctx, source)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, errReplayBuild
	}
	return &detailReplayer{module, len(m.Events), m.Allowed != "", m.Initial, domains}, nil
}

func (r *detailReplayer) Close() { r.module.Close() }

func (r *detailReplayer) Run(ctx context.Context, word []int) (Replay, error) {
	if err := ctx.Err(); err != nil {
		return Replay{}, err
	}
	if !r.module.Temporary() {
		return Replay{}, errReplayRun
	}
	// Include the initial frame. Divide before multiplying by an untrusted
	// path length or schema width. Never truncate a trace to fit the budget.
	const maxBytes = 128 << 20
	if len(word) >= maxBytes/8/(3+len(r.domains)) {
		return Replay{}, cut("REPLAY_SIZE_LIMIT")
	}
	for _, event := range word {
		if event < 0 || event >= r.events {
			return Replay{}, errors.New("invalid symbolic replay event")
		}
	}
	input, err := json.Marshal(word)
	if err != nil {
		return Replay{}, errReplayRun
	}
	// RunJSON buffers all stdout and forwards stderr. Instead read exactly
	// one fixed-width frame per visited state, keeping raw values private.
	run, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(run, filepath.Join(r.module.Dir, "driver"))
	cmd.Dir, cmd.Stdin = r.module.Dir, bytes.NewReader(input)
	out, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		if ctx.Err() != nil {
			return Replay{}, ctx.Err()
		}
		return Replay{}, errReplayRun
	}
	result, err := r.receive(ctx, out, word)
	if err != nil {
		cancel() // do not wait on a producer blocked writing a rejected frame
	}
	wait := cmd.Wait()
	if ctx.Err() != nil {
		return Replay{}, ctx.Err()
	}
	if err != nil {
		return Replay{}, err
	}
	if wait != nil {
		return Replay{}, errReplayRun
	}
	return result, nil
}

// Each frame binds its position, requested event (-1 at end) and outcome
// to the current state. A refusal does not produce another state.
func (r *detailReplayer) receive(ctx context.Context, out io.Reader, word []int) (Replay, error) {
	reader := bufio.NewReader(out)
	frame := make([]byte, 8*(3+len(r.domains)))
	at := func(i int) int64 { return int64(binary.LittleEndian.Uint64(frame[8*i:])) }
	result := Replay{Unsafe: -1, Refused: -1}
	for i := 0; ; i++ {
		if err := ctx.Err(); err != nil {
			return Replay{}, err
		}
		event := -1
		if i < len(word) {
			event = word[i]
		}
		if _, err := io.ReadFull(reader, frame); err != nil || at(0) != int64(i) || at(1) != int64(event) {
			return Replay{}, errReplayData
		}
		state := make([]int64, len(r.domains))
		for j, limit := range r.domains {
			n := at(3 + j)
			if limit != 0 && (n < 0 || n >= limit) {
				return Replay{}, errReplayData
			}
			state[j] = n
		}
		if i == 0 && !slices.Equal(state, r.initial) {
			return Replay{}, errReplayData
		}
		result.States = append(result.States, state)
		switch at(2) {
		case '+':
			if event < 0 {
				return Replay{}, errReplayData
			}
			continue
		case '-':
			if event < 0 || !r.restricted {
				return Replay{}, errReplayData
			}
			result.Refused = i
		case '!':
			result.Unsafe = i
		case '=':
			if event >= 0 {
				return Replay{}, errReplayData
			}
		default:
			return Replay{}, errReplayData
		}
		if _, err := reader.ReadByte(); err != io.EOF {
			return Replay{}, errReplayData
		}
		return result, nil
	}
}
