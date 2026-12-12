//go:build windows

package main

import (
	"errors"
	"testing"
)

func TestDeepSeekCredentialInheritance(t *testing.T) {
	for _, tc := range []struct {
		name              string
		own, legacy, skip string
		want              string
		inherited         bool
	}{
		{name: "legacy fallback", legacy: "old-test-key", want: "old-test-key", inherited: true},
		{name: "new credential has priority", own: "new-test-key", legacy: "old-test-key", want: "new-test-key"},
		{name: "forgotten inherited credential", legacy: "old-test-key", skip: "1"},
		{name: "new credential after opt out", own: "new-test-key", legacy: "old-test-key", skip: "1", want: "new-test-key"},
		{name: "fresh Windows account"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			values := map[string]string{deepSeekCredentialTarget: tc.own, legacyDeepSeekTarget: tc.legacy, noLegacyDeepSeekTarget: tc.skip}
			key, inherited, err := loadDeepSeekKey(func(target string) (string, error) {
				return values[target], nil
			})
			if err != nil || key != tc.want || inherited != tc.inherited {
				t.Fatal("unexpected credential selection")
			}
			if (modelConfig{Base: "https://other.example"}).withDefaultKey(key).Key != "" {
				t.Fatal("a Windows DeepSeek credential was offered to another provider")
			}
		})
	}
}

func TestCredentialErrorDoesNotChangeSource(t *testing.T) {
	expected := errors.New("failed to read new credential")
	key, inherited, err := loadDeepSeekKey(func(target string) (string, error) {
		if target != deepSeekCredentialTarget {
			t.Fatal("read an unrelated credential after an error")
		}
		return "", expected
	})
	if err != expected || key != "" || inherited {
		t.Fatal("unexpected result after credential error")
	}
}

func TestPublicBuildDoesNotReadPreviewCredentials(t *testing.T) {
	const base = "https://api.deepseek.com"
	oldEdition := petEdition
	t.Cleanup(func() { petEdition = oldEdition })
	petEdition = "preview"
	previewModel, previewGC := petKeyTarget(base), replayGCKeyTarget(base)
	petEdition = "public"
	publicTarget := petKeyTarget(base)
	if petProfileName() != "DotaReplayPet3Public" || publicTarget == previewModel || replayGCKeyTarget(base) == previewGC {
		t.Fatal("public settings or credentials share the preview profile")
	}
	key, err := readPetModelKey(base, func(target string) (string, error) {
		if target != publicTarget {
			t.Fatalf("public startup read the unrelated credential %q", target)
		}
		return "", nil
	})
	if err != nil || key != "" {
		t.Fatal("a clean public profile must require the user to configure their key")
	}
}
