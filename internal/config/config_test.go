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

func TestLoadOllama(t *testing.T) {
	t.Setenv("SHUSENDO_OLLAMA_URL", "")
	t.Setenv("SHUSENDO_OLLAMA_MODEL", "")
	if c := Load(); c.OllamaURL != "" || c.OllamaModel != "" {
		t.Fatalf("未設定なのに値がある: %+v", c)
	}
	t.Setenv("SHUSENDO_OLLAMA_URL", "http://h:11434")
	t.Setenv("SHUSENDO_OLLAMA_MODEL", "m")
	if c := Load(); c.OllamaURL != "http://h:11434" || c.OllamaModel != "m" {
		t.Fatalf("環境変数が反映されない: %+v", c)
	}
}
