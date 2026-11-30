package fixture

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"
)

// Month is the length of the month that monthly estimates use: 30 days.
const Month = 30 * 24 * time.Hour

// VolumeSuffix is appended to a fixture's path for its volume file.
const VolumeSuffix = ".volume.json"

// Volume is what `otelsight record` measured while it recorded a fixture:
// it turns fixture size into monthly volume without guessing.
type Volume struct {
	Signal          Signal  `json:"signal"`
	WindowSeconds   float64 `json:"window_seconds"`   // how long the recording listened
	RecordsReceived int     `json:"records_received"` // every record that arrived
	BytesReceived   int     `json:"bytes_received"`   // OTLP protobuf bytes that arrived
	RecordsKept     int     `json:"records_kept"`     // records in the fixture after sampling
}

// Factor is how many times a month of traffic is larger than the fixture:
// the sampling ratio times the months in the window. Zero when unknown.
func (v Volume) Factor() float64 {
	if v.WindowSeconds <= 0 || v.RecordsKept <= 0 {
		return 0
	}
	return float64(v.RecordsReceived) / float64(v.RecordsKept) * Month.Seconds() / v.WindowSeconds
}

// MonthlyBytes is the received traffic extrapolated to a month.
func (v Volume) MonthlyBytes() float64 {
	if v.WindowSeconds <= 0 {
		return 0
	}
	return float64(v.BytesReceived) * Month.Seconds() / v.WindowSeconds
}

// WriteVolume writes the volume file of the fixture at path.
func WriteVolume(path string, v Volume) error {
	b, _ := json.MarshalIndent(v, "", "  ") // plain values only
	return os.WriteFile(path+VolumeSuffix, append(b, '\n'), 0o644)
}

// ReadVolume reads the volume file of the fixture at path; nil when there is none.
func ReadVolume(path string) (*Volume, error) {
	b, err := os.ReadFile(path + VolumeSuffix)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("volume: %w", err)
	}
	var v Volume
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, fmt.Errorf("volume %s: %w", path+VolumeSuffix, err)
	}
	return &v, nil
}

// timeKeys are the record timestamps a time span covers.
var timeKeys = []string{"timeUnixNano", "observedTimeUnixNano", "startTimeUnixNano", "endTimeUnixNano"}

// TimeSpan is the time between the earliest and the latest record
// timestamp: an estimate of how long the telemetry took to produce.
func (d Doc) TimeSpan() time.Duration {
	var lo, hi uint64
	for _, r := range d.Records() {
		for _, k := range timeKeys {
			var ts uint64
			if _, err := fmt.Sscan(fmt.Sprint(r.Item[k]), &ts); err != nil || ts == 0 {
				continue
			}
			if lo == 0 || ts < lo {
				lo = ts
			}
			if ts > hi {
				hi = ts
			}
		}
	}
	return time.Duration(hi - lo)
}
