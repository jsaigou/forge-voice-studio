package project

import "time"

const Retention = 30 * 24 * time.Hour

const MaxNameLen = 128

type Project struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	CreatedAt  time.Time `json:"created_at"`
	ModifiedAt time.Time `json:"modified_at"`
	Clips      []Clip    `json:"clips"`
}

type Clip struct {
	ID               string  `json:"id"`
	SourceJobID      string  `json:"source_job_id"`
	Voice            string  `json:"voice"`
	Text             string  `json:"text,omitempty"`
	Format           string  `json:"format"`
	SourceDurationMs int64   `json:"source_duration_ms"`
	PositionMs       int64   `json:"position_ms"`
	TrimInMs         int64   `json:"trim_in_ms"`
	TrimOutMs        int64   `json:"trim_out_ms"`
	DelayAfterMs     int64   `json:"delay_after_ms"`
	Volume           float64 `json:"volume"`
	Alignment        []Word  `json:"alignment,omitempty"`
}

type Word struct {
	Word    string `json:"word"`
	StartMs int64  `json:"start_ms"`
	EndMs   int64  `json:"end_ms"`
}

func (c Clip) EffectiveDurationMs() int64 {
	dur := c.SourceDurationMs
	if c.TrimOutMs > 0 && c.TrimOutMs < dur {
		dur = c.TrimOutMs
	}
	dur -= c.TrimInMs
	if dur < 0 {
		dur = 0
	}
	return dur
}

func (p Project) DurationMs() int64 {
	var end int64
	for _, c := range p.Clips {
		clipEnd := c.PositionMs + c.EffectiveDurationMs() + c.DelayAfterMs
		if clipEnd > end {
			end = clipEnd
		}
	}
	return end
}

func (p Project) ClipByID(id string) (Clip, bool) {
	for _, c := range p.Clips {
		if c.ID == id {
			return c, true
		}
	}
	return Clip{}, false
}
