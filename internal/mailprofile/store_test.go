package mailprofile_test

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mailrail/internal/credentials"
	"mailrail/internal/google"
	"mailrail/internal/mailprofile"
)

type keys struct{ values map[string]string }

func (k *keys) Get(id string) (string, error) {
	if s, ok := k.values[id]; ok {
		return s, nil
	}
	return "", credentials.ErrNotFound
}
func (k *keys) Set(id, value string) error { k.values[id] = value; return nil }
func (k *keys) Delete(id string) error     { delete(k.values, id); return nil }

func TestProfileSurvivesRestartWithoutPlaintextOrAccountBleed(t *testing.T) {
	root := filepath.Join(t.TempDir(), "profile")
	ring := &keys{map[string]string{}}
	a, err := mailprofile.Open(root, "auth-client\x00first@example.invalid", ring)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.RecordIdentity("gmail", "first@example.invalid"); err != nil {
		t.Fatal(err)
	}
	if err := a.RecordIdentity("gmail", "wrong@example.invalid"); err == nil {
		t.Fatal("profile identity replaced silently")
	}
	meta := []*google.MessageMetadata{{ID: "provider-message-id", Subject: "private subject", From: "first@example.invalid"}}
	body := google.FormattedMessage{Text: "private text body", HTML: "<b>private HTML body</b>"}
	if err := a.SaveHeaders(meta); err != nil {
		t.Fatal(err)
	}
	if err := a.SaveBody(meta[0].ID, body); err != nil {
		t.Fatal(err)
	}
	if err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		blob, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, private := range []string{"first@example.invalid", "private subject", "private text body", "private HTML body", "provider-message-id"} {
			if bytes.Contains(blob, []byte(private)) || strings.Contains(p, private) {
				return errors.New("plaintext persisted")
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	reopened, err := mailprofile.Open(root, "auth-client\x00first@example.invalid", ring)
	if err != nil {
		t.Fatal(err)
	}
	got, err := reopened.LoadHeaders()
	if err != nil || len(got) != 1 || *got[0] != *meta[0] {
		t.Fatalf("headers=%+v err=%v", got, err)
	}
	actual, has, err := reopened.LoadBody(meta[0].ID)
	if err != nil || !has || !reopened.HasBody(meta[0].ID) || actual != body {
		t.Fatalf("body found=%v err=%v", has, err)
	}
	b, err := mailprofile.Open(root, "auth-client\x00second@example.invalid", ring)
	if err != nil {
		t.Fatal(err)
	}
	if other, ok, err := b.LoadBody(meta[0].ID); err != nil || ok || other != (google.FormattedMessage{}) {
		t.Fatalf("second account saw first: %v %v", ok, err)
	}
	if _, err = mailprofile.Open(root, "auth-client\x00first@example.invalid", &keys{map[string]string{}}); err == nil {
		t.Fatal("lost key was silently replaced")
	}
	bodyFiles, err := filepath.Glob(filepath.Join(root, "v1", "*", "b-*.gcm"))
	if err != nil || len(bodyFiles) != 1 {
		t.Fatalf("unexpected body files: %v %v", bodyFiles, err)
	}
	ciphertext, err := os.ReadFile(bodyFiles[0])
	if err != nil {
		t.Fatal(err)
	}
	ciphertext[len(ciphertext)-1] ^= 1
	if err := os.WriteFile(bodyFiles[0], ciphertext, 0600); err != nil {
		t.Fatal(err)
	}
	if got, found, err := reopened.LoadBody(meta[0].ID); err == nil || found || got != (google.FormattedMessage{}) {
		t.Fatalf("modified body passed authentication: %v %v", found, err)
	}
}
