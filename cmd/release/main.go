// Command release resolves GHCR tags and verifies Buildx metadata before promotion.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	"github.com/theo-bnts/aiosources/internal/buildinfo"
)

const component = `[a-z0-9]+(?:[._-][a-z0-9]+)*`

const usage = `Usage:
  release images --repository OWNER/REPO --revision SHA --output FILE
  release promotion --event FILE --revision SHA --output FILE
  release verify --repository OWNER/REPO --revision SHA --image FILE`

var (
	repositoryName = regexp.MustCompile("^" + component + "/" + component + "$")
	commitSHA      = regexp.MustCompile(`^[0-9a-f]{40}$`)
	stableVersion  = regexp.MustCompile(`^v?[0-9]+\.[0-9]+\.[0-9]+$`)
	errMetadata    = errors.New("invalid or unavailable release metadata")
)

type imageNames struct {
	registry, commit, tag string
}

// Match GitHub and Buildx keys exactly. Struct decoding would also accept
// case-insensitive aliases for fields such as "draft" and "Labels".
type metadata map[string]any

func (m metadata) object(key string) metadata {
	obj, _ := m[key].(map[string]any)
	return obj
}

func (m metadata) text(key string) string {
	s, _ := m[key].(string)
	return s
}

func images(repository, revision string) (imageNames, error) {
	repository = strings.ToLower(repository)
	if !repositoryName.MatchString(repository) {
		return imageNames{}, errors.New("invalid repository name")
	}
	if !commitSHA.MatchString(revision) {
		return imageNames{}, errors.New("invalid release revision")
	}
	registry := "ghcr.io/" + repository
	return imageNames{registry: registry, commit: registry + ":" + revision}, nil
}

// GitHub release notes and target_commitish can change independently of the
// tested commit. Resolve the release exclusively from the tag and GITHUB_SHA.
func promotion(data []byte, revision string) (imageNames, error) {
	var event metadata
	if err := json.Unmarshal(data, &event); err != nil {
		return imageNames{}, errMetadata
	}
	r := event.object("release")
	if r["draft"] != false || r["prerelease"] != false {
		return imageNames{}, errors.New("only a published stable release can update stable tags")
	}
	tag := r.text("tag_name")
	if len(tag) > 128 || !stableVersion.MatchString(tag) {
		return imageNames{}, errors.New("use a stable version tag such as 2.8.0")
	}
	names, err := images(event.object("repository").text("full_name"), revision)
	if err != nil {
		return imageNames{}, err
	}
	names.tag = strings.TrimPrefix(tag, "v")
	// The image already exists and displays this constant, not the tag.
	if names.tag != buildinfo.Release {
		return imageNames{}, fmt.Errorf("tag %s does not match version %s in internal/buildinfo", names.tag, buildinfo.Release)
	}
	return names, nil
}

func verifyImage(data []byte, repository, revision string) error {
	if _, err := images(repository, revision); err != nil {
		return err
	}
	var configs metadata
	if err := json.Unmarshal(data, &configs); err != nil || len(configs) != 2 {
		return errors.New("the tested image must contain Linux amd64 and arm64")
	}
	for _, arch := range []string{"amd64", "arm64"} {
		image := configs.object("linux/" + arch)
		if image["os"] != "linux" || image["architecture"] != arch {
			return errors.New("image platform mismatch")
		}
		labels := image.object("config").object("Labels")
		if labels["org.opencontainers.image.revision"] != revision {
			return errors.New("image revision does not match the release commit")
		}
		if strings.ToLower(labels.text("org.opencontainers.image.source")) != "https://github.com/"+strings.ToLower(repository) {
			return errors.New("image source does not match the release repository")
		}
	}
	return nil
}

func (n imageNames) appendTo(path string) error {
	out, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return errMetadata
	}
	lines := "ghcr=" + n.registry + "\ncommit_image=" + n.commit + "\n"
	if n.tag != "" {
		lines += "tag=" + n.tag + "\n"
	}
	_, err = io.WriteString(out, lines)
	if closeErr := out.Close(); err != nil || closeErr != nil {
		return errMetadata
	}
	return nil
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("expected images, promotion or verify")
	}
	cmd := args[0]
	if cmd == "--help" || cmd == "-h" {
		return flag.ErrHelp
	}
	flags := flag.NewFlagSet(cmd, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	revision := flags.String("revision", "", "full commit SHA")
	var repository, input, output string
	switch cmd {
	case "images", "verify":
		flags.StringVar(&repository, "repository", "", "owner/repository")
	case "promotion":
		flags.StringVar(&input, "event", "", "release event JSON")
	default:
		return errors.New("expected images, promotion or verify")
	}
	if cmd == "verify" {
		flags.StringVar(&input, "image", "", "Buildx image metadata JSON")
	} else {
		flags.StringVar(&output, "output", "", "GitHub Actions output file")
	}
	if err := flags.Parse(args[1:]); errors.Is(err, flag.ErrHelp) {
		return err
	} else if err != nil || flags.NArg() != 0 {
		return errMetadata
	}

	var names imageNames
	var err error
	if cmd == "images" {
		names, err = images(repository, *revision)
	} else {
		data, readErr := os.ReadFile(input)
		if readErr != nil {
			return errMetadata
		}
		if cmd == "verify" {
			return verifyImage(data, repository, *revision)
		}
		names, err = promotion(data, *revision)
	}
	if err != nil {
		return err
	}
	return names.appendTo(output)
}

func main() {
	if err := run(os.Args[1:]); errors.Is(err, flag.ErrHelp) {
		fmt.Println(usage)
	} else if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
