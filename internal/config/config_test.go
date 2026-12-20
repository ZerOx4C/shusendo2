package config

import "testing"

func TestLoad(t *testing.T) {
	t.Setenv("SHUSENDO_DATA_DIR", "")
	if got := Load().DataDir; got != "/data" {
		t.Fatalf("既定値が想定と違う: %q", got)
	}
	t.Setenv("SHUSENDO_DATA_DIR", "/x")
	if got := Load().DataDir; got != "/x" {
		t.Fatalf("環境変数が反映されない: %q", got)
	}
}
