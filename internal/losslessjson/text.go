// Package losslessjson checks verification inputs before encoding/json can
// silently replace invalid Unicode with U+FFFD.
package losslessjson

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
	"unicode/utf16"
	"unicode/utf8"
)

var ErrSurrogate = errors.New("unpaired surrogate in JSON")

// Check requires one complete JSON value. The caller owns key and type policy.
func Check(data []byte) error {
	if !utf8.Valid(data) || !json.Valid(data) {
		return errors.New("invalid JSON or UTF-8")
	}
	// json.Valid guarantees the length and hex syntax of each escape.
	for {
		i := bytes.IndexByte(data, '\\')
		if i < 0 {
			return nil
		}
		if data[i+1] != 'u' {
			data = data[i+2:]
			continue
		}
		u, _ := strconv.ParseUint(string(data[i+2:i+6]), 16, 16)
		data = data[i+6:]
		if utf16.IsSurrogate(rune(u)) {
			if !bytes.HasPrefix(data, []byte(`\u`)) {
				return ErrSurrogate
			}
			v, _ := strconv.ParseUint(string(data[2:6]), 16, 16)
			if utf16.DecodeRune(rune(u), rune(v)) == utf8.RuneError {
				return ErrSurrogate
			}
			data = data[6:]
		}
	}
}
