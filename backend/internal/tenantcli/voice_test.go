package tenantcli

import (
	"errors"
	"testing"
)

func TestTenantVoiceTTSUsesScopedKeyAndRejectsUnverifiedMusic(t *testing.T) {
	s := openTest(t)
	created, err := s.CreateAccount(AccountCreateRequest{
		Name: "Khách hàng Voice", RequestsPerMinute: 60,
		Models: []AccountModelChoice{{Kind: "voice", UpstreamModel: "grok-tts", Provider: "xai", PriceCredits: 4}},
	})
	if err != nil {
		t.Fatal(err)
	}
	identity, err := s.Authenticate(created.APIKey)
	if err != nil {
		t.Fatal(err)
	}
	model, err := s.DefaultModelForKey(identity.Key, "voice")
	if err != nil || model.Kind != "voice" {
		t.Fatalf("Voice model default: %+v, %v", model, err)
	}
	if _, err := s.Submit(identity, model.ID, "voice", "generate", "music-denied-001", []byte(`{"task":"music","input":"tạo một bài hát"}`)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("music should be disabled until a verified provider exists: %v", err)
	}
	if _, err := s.Submit(identity, model.ID, "voice", "generate", "voice-reference-001", []byte(`{"input":"xin chào","references":["other-customer-media"]}`)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("TTS must reject unrelated reference IDs: %v", err)
	}
	if _, err := s.Submit(identity, model.ID, "voice", "generate", "voice-format-001", []byte(`{"input":"xin chào","response_format":"flac"}`)); !errors.Is(err, ErrInvalid) || s.Usage(created.User.ID, created.Key.ID) != 0 {
		t.Fatalf("xAI does not accept FLAC; reject before reservation: %v", err)
	}
	job, err := s.Submit(identity, model.ID, "voice", "generate", "voice-tts-test-001", []byte(`{"task":"tts","input":"Xin chào","voice":"eve"}`))
	if err != nil || job.Kind != "voice" || job.Status != "queued" || job.Reserved != 4 {
		t.Fatalf("TTS reservation: %+v, %v", job, err)
	}
	retry, err := s.Submit(identity, model.ID, "voice", "generate", "voice-tts-test-001", []byte(`{"task":"tts","input":"Xin chào","voice":"eve"}`))
	if err != nil || retry.ID != job.ID {
		t.Fatalf("TTS idempotency: %+v, %v", retry, err)
	}
}

func TestTenantMediaRecognizesGeneratedSpeechFormats(t *testing.T) {
	for _, tc := range []struct {
		name string
		data []byte
		mime string
	}{
		{"MP3 ID3", []byte("ID3\x04\x00\x00\x00\x00"), "audio/mpeg"},
		{"MP3 frame", []byte{0xff, 0xfb, 0x90, 0x64}, "audio/mpeg"},
		{"WAV", []byte("RIFF\x00\x00\x00\x00WAVEfmt "), "audio/wav"},
		{"FLAC", []byte("fLaC\x00\x00"), "audio/flac"},
		{"Opus", []byte("OggS\x00\x00"), "audio/ogg"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := mediaMIME(tc.data); got != tc.mime {
				t.Fatalf("mediaMIME(%s) = %q, want %q", tc.name, got, tc.mime)
			}
		})
	}
}
