package performance

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

const areaPrefix = "aiosources-performance-pg-"

var ErrPostgresTools = errors.New("PostgreSQL 19 tools are required for reproducible checks")

// The workspace and temporary cluster retain independent ownership records.
// Keep the field names compatible with already prepared snapshots.
type owner struct {
	Root     string `json:"root"`
	UID      int    `json:"uid"`
	Token    string `json:"token"`
	Port     int    `json:"port"`
	Password string `json:"password"`
	PGBin    string `json:"pg_bin"`
	Area     string `json:"database_area"`
}

type marker struct {
	Token string `json:"token"`
	UID   int    `json:"uid"`
}

func readJSON(path string, value any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, value)
}

// CreateTemp starts at 0600. A failed encode or close leaves the previous
// baseline or owner record intact, and no credentials visible via the umask.
func privateJSON(path string, value any) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".private-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	enc := json.NewEncoder(file)
	enc.SetIndent("", "  ")
	if err := errors.Join(enc.Encode(value), file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func digestFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func unusedPort() (int, error) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	return l.Addr().(*net.TCPAddr).Port, l.Close()
}

func password() string {
	var secret [32]byte
	rand.Read(secret[:])
	return base64.RawURLEncoding.EncodeToString(secret[:])
}

func ensureDirectory(path string) error {
	for p := path; ; p = filepath.Dir(p) {
		info, err := os.Lstat(p)
		if err == nil && info.Mode()&os.ModeSymlink != 0 {
			return errors.New("performance workspace must not be a symbolic link")
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if filepath.Dir(p) == p {
			break
		}
	}
	return os.MkdirAll(path, 0700)
}

func verifyArea(state owner) error {
	parent, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		return err
	}
	info, err := os.Lstat(state.Area)
	if err != nil || !info.IsDir() || filepath.Dir(state.Area) != parent ||
		!strings.HasPrefix(filepath.Base(state.Area), areaPrefix) || int(info.Sys().(*syscall.Stat_t).Uid) != os.Getuid() {
		return errors.New("owned temporary database area is missing or invalid")
	}
	var m marker
	if err := readJSON(filepath.Join(state.Area, "owner.json"), &m); err != nil {
		return err
	}
	if state.Token == "" || m != (marker{state.Token, state.UID}) {
		return errors.New("temporary database owner mismatch")
	}
	return nil
}

func checkPostgres(ctx context.Context, bin string) error {
	version, err := exec.CommandContext(ctx, filepath.Join(bin, "pg_config"), "--version").Output()
	if err != nil {
		return errors.Join(ErrPostgresTools, err)
	}
	if !strings.HasPrefix(string(version), "PostgreSQL 19.") {
		return ErrPostgresTools
	}
	return nil
}

func createOwner(ctx context.Context, root, pgBin string) (owner, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return owner{}, err
	}
	if len(entries) > 0 {
		return owner{}, errors.New("refusing an unowned performance workspace")
	}
	if pgBin == "" {
		bin, err := exec.CommandContext(ctx, "pg_config", "--bindir").Output()
		if err != nil {
			return owner{}, errors.Join(ErrPostgresTools, err)
		}
		pgBin = strings.TrimSpace(string(bin))
	}
	bin, err := filepath.Abs(pgBin)
	if err != nil {
		return owner{}, err
	}
	bin, err = filepath.EvalSymlinks(bin)
	if err != nil {
		return owner{}, errors.Join(ErrPostgresTools, err)
	}
	if err := checkPostgres(ctx, bin); err != nil {
		return owner{}, err
	}
	port, err := unusedPort()
	if err != nil {
		return owner{}, err
	}
	parent, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		return owner{}, err
	}
	area, err := os.MkdirTemp(parent, areaPrefix)
	if err != nil {
		return owner{}, err
	}
	var token [24]byte
	rand.Read(token[:])
	state := owner{Root: root, UID: os.Getuid(), Token: hex.EncodeToString(token[:]), Port: port, Password: password(), PGBin: bin, Area: area}
	if err = privateJSON(filepath.Join(area, "owner.json"), marker{state.Token, state.UID}); err == nil {
		err = privateJSON(filepath.Join(root, "owner.json"), state)
	}
	if err != nil {
		os.RemoveAll(area)
		return owner{}, err
	}
	return state, nil
}

func openWorkspace(ctx context.Context, root, pgBin string) (*database, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if err := ensureDirectory(root); err != nil {
		return nil, err
	}
	// Serialize initialization as well as running a measurement. pg_ctl's
	// own PID file only exists once the cluster has started.
	lock, err := os.Open(root)
	if err != nil {
		return nil, err
	}
	db := &database{lock: lock}
	opened := false
	defer func() {
		if !opened {
			lock.Close()
		}
	}()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return nil, fmt.Errorf("cannot acquire performance workspace: %w", err)
	}
	path := filepath.Join(root, "owner.json")
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		state, err := createOwner(ctx, root, pgBin)
		if err != nil {
			return nil, err
		}
		db.owner = state
	case err != nil:
		return nil, err
	case !info.Mode().IsRegular():
		return nil, errors.New("invalid workspace owner file")
	default:
		if err := readJSON(path, &db.owner); err != nil {
			return nil, err
		}
		if db.Root != root || db.UID != os.Getuid() {
			return nil, errors.New("performance workspace owner mismatch")
		}
		if db.Password == "" || db.Port < 1 || db.Port > 65535 || !filepath.IsAbs(db.PGBin) {
			return nil, errors.New("invalid database ownership record")
		}
		if err := verifyArea(db.owner); err != nil {
			return nil, err
		}
		if err := checkPostgres(ctx, db.PGBin); err != nil {
			return nil, err
		}
	}
	if err := os.Chmod(root, 0700); err != nil {
		return nil, err
	}
	opened = true
	return db, nil
}
