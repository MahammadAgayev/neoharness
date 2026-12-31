package store

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"slices"

	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

// eventTail scans backward for newlines. Lines that span chunks are read
// once, when their start is found, so a long line does not grow the chunk.
func eventTail(f *os.File, n int) ([]protocol.Event, error) {
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	size := info.Size()
	chunk := make([]byte, min(size, 64*1024))
	var out []protocol.Event
	end := size
	add := func(start, low, high int64) error {
		if start == end {
			return nil
		}
		if end-start >= maxEventLine {
			return fmt.Errorf("transcript entry exceeds %d bytes", maxEventLine)
		}
		var line []byte
		if end <= high {
			line = chunk[start-low : end-low]
		} else {
			line = make([]byte, end-start)
			if _, err := f.ReadAt(line, start); err != nil {
				return err
			}
		}
		var ev protocol.Event
		if json.Unmarshal(line, &ev) == nil {
			ev.Offset = min(end+1, size)
			out = append(out, ev)
		}
		return nil
	}
	for high := size; high > 0 && len(out) < n; {
		low := max(0, high-int64(len(chunk)))
		part := chunk[:high-low]
		if _, err := f.ReadAt(part, low); err != nil {
			return nil, err
		}
		for len(part) > 0 && len(out) < n {
			i := bytes.LastIndexByte(part, '\n')
			if i < 0 {
				break
			}
			start := low + int64(i) + 1
			if err := add(start, low, high); err != nil {
				return nil, err
			}
			end, part = start-1, part[:i]
		}
		if len(out) < n && end-low >= maxEventLine {
			return nil, fmt.Errorf("transcript entry exceeds %d bytes", maxEventLine)
		}
		if low == 0 && len(out) < n {
			if err := add(0, low, high); err != nil {
				return nil, err
			}
		}
		high = low
	}
	slices.Reverse(out)
	return out, nil
}
