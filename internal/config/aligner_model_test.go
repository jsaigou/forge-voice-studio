package config

import "testing"

func TestAlignerModelComesFromTheEnvironment(t *testing.T) {
	t.Setenv("VOICE_STUDIO_ALIGNER_MODEL", "my-aligner")
	c := defaults()
	applyEnv(&c)
	if c.AlignerModel != "my-aligner" {
		t.Errorf("AlignerModel = %q, want my-aligner", c.AlignerModel)
	}
}
