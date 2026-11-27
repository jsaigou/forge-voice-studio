package httpapi

import "github.com/jsaigou/forge-voice-studio/internal/job"

// spokenOf is the words of a job as the node speaks them: its input with the style tags removed. The aligner and the timeline work on the spoken words; with the
// tags in the text the alignment would fail.
func spokenOf(j job.Job) string {
	if j.Spoken != "" {
		return j.Spoken
	}
	return j.Input
}
