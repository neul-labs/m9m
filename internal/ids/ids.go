// Package ids generates identifiers for stored records.
package ids

import (
	"fmt"
	"sync/atomic"
	"time"
)

var counter atomic.Uint64

// New returns an ID made of prefix, the current time and a counter. The time
// alone repeats when the clock is coarser than the calls, as on Windows and
// macOS. With a short prefix the result fits the VARCHAR(36) id columns.
func New(prefix string) string {
	return fmt.Sprintf("%s_%d_%d", prefix, time.Now().UnixNano(), counter.Add(1))
}
