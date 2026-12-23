package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/theo-bnts/aiosources/internal/buildinfo"
)

const (
	repository = "Example/AIOSources"
	revision   = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	registry   = "ghcr.io/example/aiosources"
)

func encode(t *testing.T, data any) []byte {
	t.Helper()
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func event(release map[string]any) map[string]any {
	return map[string]any{"repository": map[string]string{"full_name": repository}, "release": release}
}

func stable() map[string]any {
	return map[string]any{"tag_name": "v" + buildinfo.Release, "draft": false, "prerelease": false}
}

func configs() map[string]map[string]any {
	result := make(map[string]map[string]any)
	for _, arch := range []string{"amd64", "arm64"} {
		result["linux/"+arch] = map[string]any{
			"os": "linux", "architecture": arch, "config": map[string]map[string]string{
				"Labels": {"org.opencontainers.image.revision": revision, "org.opencontainers.image.source": "https://github.com/" + repository},
			},
		}
	}
	return result
}

func TestBuildUsesOnlyFullCommit(t *testing.T) {
	got, err := images(repository, revision)
	if err != nil || got != (imageNames{registry, registry + ":" + revision, ""}) {
		t.Fatal(got, err)
	}
}

func TestPromotionUsesTestedCommitIndependentlyOfNotes(t *testing.T) {
	r := stable()
	r["target_commitish"] = "main"
	for _, tag := range []string{"v" + buildinfo.Release, buildinfo.Release} {
		r["tag_name"] = tag
		for _, body := range []any{nil, "", "## Notes", `<!-- AIOSources image {"digest":"wrong"} -->`} {
			r["body"] = body
			got, err := promotion(encode(t, event(r)), revision)
			if err != nil || got != (imageNames{registry, registry + ":" + revision, buildinfo.Release}) {
				t.Fatal(got, err)
			}
		}
	}
}

func TestPromotionRejectsDraftPreviewAndMalformedEvents(t *testing.T) {
	for key, values := range map[string][]any{
		"prerelease": {true, nil, 0}, "draft": {true, nil, "false"},
		"tag_name": {"preview", "latest", "stable", revision, buildinfo.Release + "-rc.1", buildinfo.Release + "\nother=value", 12, strings.Repeat("1", 125) + ".2.0"},
	} {
		for _, value := range values {
			r := stable()
			r[key] = value
			if _, err := promotion(encode(t, event(r)), revision); err == nil {
				t.Errorf("accepted %s=%v", key, value)
			}
		}
	}
	for _, data := range []any{nil, []any{}, map[string]any{"release": []any{}}, map[string]any{}, map[string]any{"release": stable()}, event(map[string]any{"tag_name": "v1.2.3"})} {
		if _, err := promotion(encode(t, data), revision); err == nil {
			t.Errorf("accepted %v", data)
		}
	}
}

func TestPromotionRejectsTagsThatDifferFromTheBuiltVersion(t *testing.T) {
	r := stable()
	for _, tag := range []string{"0.0.1", "v0.0.1", "1" + buildinfo.Release} {
		r["tag_name"] = tag
		if _, err := promotion(encode(t, event(r)), revision); err == nil || !strings.Contains(err.Error(), buildinfo.Release) {
			t.Errorf("promoted %s although the image displays %s: %v", tag, buildinfo.Release, err)
		}
	}
}

func TestUnsafeImageNamesAndRevisions(t *testing.T) {
	for _, name := range []string{"../example", "example/image\nother=value", "example/image:tag", "example/image/extra", "one", ""} {
		if _, err := images(name, revision); err == nil {
			t.Errorf("accepted %q", name)
		}
	}
	for _, ref := range []string{"", "main", revision[:12], revision + "\ntag=latest"} {
		if _, err := images(repository, ref); err == nil {
			t.Errorf("accepted %q", ref)
		}
	}
}

func TestMetadataFieldNamesAreExact(t *testing.T) {
	r := stable()
	delete(r, "draft")
	r["Draft"] = false
	if _, err := promotion(encode(t, event(r)), revision); err == nil {
		t.Fatal("accepted a missing draft flag")
	}
	raw := strings.Replace(string(encode(t, configs())), `"Labels"`, `"labels"`, 1)
	if verifyImage([]byte(raw), repository, revision) == nil {
		t.Fatal("accepted a missing Labels object")
	}
}

func TestVerifyRequiresBothLinuxArchitectures(t *testing.T) {
	if err := verifyImage(encode(t, configs()), repository, revision); err != nil {
		t.Fatal(err)
	}
	extra := configs()
	extra["linux/386"] = map[string]any{}
	for _, data := range []any{nil, []any{}, map[string]any{}, map[string]any{"linux/arm64": configs()["linux/arm64"]}, extra} {
		if verifyImage(encode(t, data), repository, revision) == nil {
			t.Errorf("accepted %v", data)
		}
	}
}

func TestVerifyChecksEachPlatformAndLabel(t *testing.T) {
	for platform := range configs() {
		for field, value := range map[string]any{"architecture": "wrong", "os": "windows", "config": nil} {
			data := configs()
			data[platform][field] = value
			if verifyImage(encode(t, data), repository, revision) == nil {
				t.Errorf("accepted %s %s", platform, field)
			}
		}
		for _, label := range []string{"org.opencontainers.image.revision", "org.opencontainers.image.source"} {
			data := configs()
			data[platform]["config"].(map[string]map[string]string)["Labels"][label] = strings.Repeat("b", 40)
			if verifyImage(encode(t, data), repository, revision) == nil {
				t.Errorf("accepted %s %s", platform, label)
			}
		}
	}
}

func TestWorkflowCommands(t *testing.T) {
	dir := t.TempDir()
	output, release, image := filepath.Join(dir, "output"), filepath.Join(dir, "event.json"), filepath.Join(dir, "image.json")
	for path, data := range map[string]any{release: event(stable()), image: configs()} {
		if err := os.WriteFile(path, encode(t, data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{
		{"images", "--repository", repository, "--output", output},
		{"promotion", "--event", release, "--output", output},
		{"verify", "--repository", repository, "--image", image},
	} {
		if err := run(append(args, "--revision", revision)); err != nil {
			t.Fatal(err)
		}
	}
	if err := run([]string{"promotion", "--event", image, "--output", output, "--revision", revision}); err == nil {
		t.Fatal("promoted an invalid event")
	}
	lines := "ghcr=" + registry + "\ncommit_image=" + registry + ":" + revision + "\n"
	if got, err := os.ReadFile(output); err != nil || string(got) != lines+lines+"tag="+buildinfo.Release+"\n" {
		t.Fatalf("outputs %q, err %v", got, err)
	}
}
