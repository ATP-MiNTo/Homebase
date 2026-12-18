package supervisor

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ATP-MiNTo/HomeBase/server/internal/manifest"
)

// runMode is how a start launches the app: the start command from the clone, or the installed
// desktop build (docs/features/desktop-apps.md).
type runMode string

const (
	modeSource  runMode = "source"
	modeDesktop runMode = "desktop"
	// modeInstall is the program run with --install-update. It is only ever stored on runs and
	// held by a run during an install; an app's card never shows it.
	modeInstall runMode = "install"
)

// chooseMode is the whole decision. A desktop run needs a desktop path in the manifest for this
// OS and an installed file found for it. "Run last working version" is a source run by
// definition: it checks out an older commit of the clone.
func chooseMode(declared, found, lastGood bool) runMode {
	if declared && found && !lastGood {
		return modeDesktop
	}
	return modeSource
}

// DesktopEnv is what the resolver reads from the machine. The zero value reads the real
// environment, the user's home folder, /Applications, /usr/bin and /opt; tests set every field.
type DesktopEnv struct {
	// Getenv reads an environment variable; os.Getenv when nil.
	Getenv func(string) string
	// Home returns the user's home folder; os.UserHomeDir when nil.
	Home func() (string, error)
	// SystemApplications is the folder /Applications stands for; "/Applications" when empty.
	SystemApplications string
	// SystemBin is the folder /usr/bin stands for; "/usr/bin" when empty.
	SystemBin string
	// SystemOpt is the folder /opt stands for; "/opt" when empty.
	SystemOpt string
}

func (e DesktopEnv) getenv(k string) string {
	if e.Getenv != nil {
		return e.Getenv(k)
	}
	return os.Getenv(k)
}

func (e DesktopEnv) home() (string, error) {
	if e.Home != nil {
		return e.Home()
	}
	return os.UserHomeDir()
}

func (e DesktopEnv) systemApplications() string {
	if e.SystemApplications != "" {
		return e.SystemApplications
	}
	return "/Applications"
}

func (e DesktopEnv) systemBin() string {
	if e.SystemBin != "" {
		return e.SystemBin
	}
	return "/usr/bin"
}

func (e DesktopEnv) systemOpt() string {
	if e.SystemOpt != "" {
		return e.SystemOpt
	}
	return "/opt"
}

// Errors of resolveDesktop. They only reach the log: a desktop build that cannot be used means a
// source run.
var (
	errDesktopPath     = errors.New("the desktop path is not one HomeBase launches")
	errDesktopRoot     = errors.New("the folder the desktop path starts in is not set or not absolute")
	errDesktopNotFound = errors.New("the desktop build is not installed")
	errDesktopNotFile  = errors.New("the desktop build is not a regular file")
	errDesktopEscapes  = errors.New("the desktop build resolves outside its install folder")
	errDesktopNotExec  = errors.New("the desktop build is not executable")
)

// resolveDesktop expands the manifest's desktop path for goos ("windows", "darwin" or "linux")
// and checks the file: it exists and is a regular file (with an execute bit on Linux), and after
// symbolic links it is still under the install folder the path starts in. It returns the
// resolved absolute path to run. Read-only: one stat and the link resolution of the file and its
// root, called on a scan or folder change and once per Start, never per list request.
func resolveDesktop(env DesktopEnv, goos, path string) (string, error) {
	root, segs, err := desktopRoot(env, goos, path)
	if err != nil {
		return "", err
	}
	for _, s := range segs {
		if s == "" || s == "." || s == ".." || strings.ContainsAny(s, "/\\\x00") {
			return "", errDesktopPath
		}
	}
	if !filepath.IsAbs(root) {
		return "", errDesktopRoot
	}
	full := filepath.Join(append([]string{root}, segs...)...)
	info, err := os.Stat(full)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", errDesktopNotFound
		}
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errDesktopNotFile
	}
	if goos == "linux" && info.Mode().Perm()&0o111 == 0 {
		return "", errDesktopNotExec
	}
	resolved, err := filepath.EvalSymlinks(full)
	if err != nil {
		return "", err
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(realRoot, resolved)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", errDesktopEscapes
	}
	return resolved, nil
}

// desktopRoot splits path into the install folder it starts in and the segments below it.
func desktopRoot(env DesktopEnv, goos, path string) (string, []string, error) {
	switch goos {
	case "windows":
		lower := strings.ToLower(path)
		const local, programs = `%localappdata%\`, `%programfiles%\`
		var root, rest string
		switch {
		case strings.HasPrefix(lower, local):
			base := env.getenv("LOCALAPPDATA")
			if base == "" || !filepath.IsAbs(base) {
				return "", nil, errDesktopRoot
			}
			root, rest = base, path[len(local):]
		case strings.HasPrefix(lower, programs):
			root, rest = env.getenv("ProgramFiles"), path[len(programs):]
		default:
			return "", nil, errDesktopPath
		}
		if strings.Contains(rest, "%") || strings.Contains(rest, "/") {
			return "", nil, errDesktopPath
		}
		return root, strings.Split(rest, `\`), nil
	case "darwin":
		var root, rest string
		switch {
		case strings.HasPrefix(path, "/Applications/"):
			root, rest = env.systemApplications(), path[len("/Applications/"):]
		case strings.HasPrefix(path, "~/Applications/"):
			home, err := env.home()
			if err != nil || home == "" {
				return "", nil, fmt.Errorf("%w: %v", errDesktopRoot, err)
			}
			root, rest = filepath.Join(home, "Applications"), path[len("~/Applications/"):]
		default:
			return "", nil, errDesktopPath
		}
		return root, strings.Split(rest, "/"), nil
	case "linux":
		var root, rest string
		switch {
		case strings.HasPrefix(path, "/usr/bin/"):
			root, rest = env.systemBin(), path[len("/usr/bin/"):]
		case strings.HasPrefix(path, "/opt/"):
			root, rest = env.systemOpt(), path[len("/opt/"):]
		case strings.HasPrefix(path, "~/.local/bin/"), strings.HasPrefix(path, "~/Applications/"):
			home, err := env.home()
			if err != nil || home == "" {
				return "", nil, fmt.Errorf("%w: %v", errDesktopRoot, err)
			}
			if strings.HasPrefix(path, "~/.local/bin/") {
				root, rest = filepath.Join(home, ".local", "bin"), path[len("~/.local/bin/"):]
			} else {
				root, rest = filepath.Join(home, "Applications"), path[len("~/Applications/"):]
			}
		default:
			return "", nil, errDesktopPath
		}
		if strings.Contains(rest, "%") || strings.Contains(rest, `\`) {
			return "", nil, errDesktopPath
		}
		return root, strings.Split(rest, "/"), nil
	}
	return "", nil, errDesktopPath
}

// probeDesktop reports whether the desktop build named for this OS is installed. It does file
// system work, so the caller must not hold mu.
func (m *Manager) probeDesktop(man *manifest.Manifest) bool {
	path := man.Desktop.For(m.cfg.GOOS)
	if path == "" {
		return false
	}
	_, err := resolveDesktop(m.cfg.Desktop, m.cfg.GOOS, path)
	return err == nil
}
