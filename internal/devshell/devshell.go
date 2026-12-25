package devshell

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"text/template"

	"git.kwkaiser.io/kwkaiser/tmt/internal/tmt"
)

const (
	FlakeDir  = ".tmt-flake"
	flakeFile = "flake.nix"
	lockFile  = "flake.lock"
	envrcFile = ".envrc"
	cacheFile = "lock-cache"
)

var systems = []string{"aarch64-darwin", "aarch64-linux", "x86_64-darwin", "x86_64-linux"}

var userCacheDir = os.UserCacheDir

type Writer struct{}

var _ tmt.DevShell = Writer{}

func New() Writer {
	return Writer{}
}

type follow struct {
	Name   string
	Target string
}

type repo struct {
	Name     string
	URL      string
	Follows  []follow
	inputs   []string
	modified int64
	hasPkgs  bool
	stable   bool
}

type lockInfo struct {
	modified int64
	hasPkgs  bool
	inputs   []string
}

func (Writer) Write(ctx context.Context, t tmt.Task) error {
	repos, envs, err := scan(ctx, t)
	if err != nil {
		return err
	}
	primary := -1
	for i, r := range repos {
		if r.hasPkgs && (primary < 0 || r.modified > repos[primary].modified) {
			primary = i
		}
	}
	flakeDir := filepath.Join(t.Dir, FlakeDir)
	var flake []byte
	if primary < 0 {
		repos = nil
		if err := os.RemoveAll(flakeDir); err != nil {
			return err
		}
	} else {
		primaryInputs := make(map[string]bool, len(repos[primary].inputs))
		for _, name := range repos[primary].inputs {
			primaryInputs[name] = true
		}
		for i := range repos {
			if i == primary {
				continue
			}
			follows := map[string]string{}
			if repos[i].hasPkgs {
				follows["nixpkgs"] = repos[primary].Name + "/nixpkgs"
			}
			for _, name := range repos[i].inputs {
				if name == "self" || name == "nixpkgs" {
					continue
				}
				if primaryInputs[name] {
					follows[name] = repos[primary].Name + "/" + name
				}
			}
			names := make([]string, 0, len(follows))
			for name := range follows {
				names = append(names, name)
			}
			sort.Strings(names)
			for _, name := range names {
				repos[i].Follows = append(repos[i].Follows, follow{Name: name, Target: follows[name]})
			}
		}
		flake, err = renderFlake(repos, repos[primary].Name)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(flakeDir, 0o755); err != nil {
			return err
		}
	}
	envrc := filepath.Join(t.Dir, envrcFile)
	if len(repos) == 0 && len(envs) == 0 {
		if err := os.Remove(envrc); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	refresh := ""
	if t.Topic != "" {
		self := t.Self
		if self == "" {
			self = "tmt"
		}
		refresh = shellQuote(self) + " __devshell " + shellQuote(t.Topic)
	}
	envrcData := renderEnvrc(repos, envs, refresh)
	if _, err := writeFileIfChanged(envrc, envrcData); err != nil {
		return err
	}
	if primary < 0 {
		return nil
	}
	flakePath := filepath.Join(flakeDir, flakeFile)
	flakeChanged, err := writeFileIfChanged(flakePath, flake)
	if err != nil {
		return err
	}
	cachePath := ""
	if allStable(repos) {
		if p, err := lockCachePath(flake); err == nil {
			cachePath = p
		}
	}
	cachePathFile := filepath.Join(flakeDir, cacheFile)
	if cachePath != "" {
		if _, err := writeFileIfChanged(cachePathFile, []byte(cachePath+"\n")); err != nil {
			return err
		}
		if data, err := os.ReadFile(cachePath); err == nil {
			lockPath := filepath.Join(flakeDir, lockFile)
			if flakeChanged {
				if err := os.WriteFile(lockPath, data, 0o644); err != nil {
					return err
				}
			} else if _, err := os.Stat(lockPath); errors.Is(err, fs.ErrNotExist) {
				if err := os.WriteFile(lockPath, data, 0o644); err != nil {
					return err
				}
			}
		}
	} else if err := os.Remove(cachePathFile); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return syncGit(ctx, flakeDir)
}

func syncGit(ctx context.Context, dir string) error {
	if _, err := writeFileIfChanged(filepath.Join(dir, ".gitignore"), []byte(cacheFile+"\n")); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); errors.Is(err, fs.ErrNotExist) {
		if _, err := gitCmd(ctx, dir, nil, "init", "-q"); err != nil {
			return err
		}
		if _, err := gitCmd(ctx, dir, nil, "symbolic-ref", "HEAD", "refs/heads/main"); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if _, err := gitCmd(ctx, dir, nil, "rm", "-q", "--cached", "--ignore-unmatch", lockFile); err != nil {
		return err
	}
	if _, err := gitCmd(ctx, dir, nil, "add", "-f", flakeFile, ".gitignore"); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(dir, lockFile)); err == nil {
		if _, err := gitCmd(ctx, dir, nil, "add", "-f", lockFile); err != nil {
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	tree, err := gitCmd(ctx, dir, nil, "write-tree")
	if err != nil {
		return err
	}
	env := []string{
		"GIT_AUTHOR_NAME=tmt",
		"GIT_AUTHOR_EMAIL=tmt@localhost",
		"GIT_AUTHOR_DATE=@0 +0000",
		"GIT_COMMITTER_NAME=tmt",
		"GIT_COMMITTER_EMAIL=tmt@localhost",
		"GIT_COMMITTER_DATE=@0 +0000",
	}
	commit, err := gitCmd(ctx, dir, env, "commit-tree", tree, "-m", "tmt")
	if err != nil {
		return err
	}
	_, err = gitCmd(ctx, dir, nil, "update-ref", "refs/heads/main", commit)
	return err
}

func gitCmd(ctx context.Context, dir string, env []string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", errors.New(strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

func lockCachePath(flake []byte) (string, error) {
	dir, err := userCacheDir()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(flake)
	return filepath.Join(dir, "tmt", "locks", hex.EncodeToString(sum[:]), lockFile), nil
}

func allStable(repos []repo) bool {
	if len(repos) == 0 {
		return false
	}
	for _, r := range repos {
		if !r.stable {
			return false
		}
	}
	return true
}

func scan(ctx context.Context, t tmt.Task) ([]repo, []string, error) {
	entries, err := os.ReadDir(t.Dir)
	if err != nil {
		return nil, nil, err
	}
	var repos []repo
	var envs []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		path := filepath.Join(t.Dir, e.Name())
		envs = append(envs, dotenvs(e.Name(), filepath.Join(path, envrcFile))...)
		if e.Type()&fs.ModeSymlink != 0 || !definesShell(filepath.Join(path, flakeFile)) {
			continue
		}
		real, err := filepath.EvalSymlinks(path)
		if err != nil {
			return nil, nil, err
		}
		inputURL, stable := repoURL(ctx, t.Base, e.Name(), path, real)
		info := readLock(filepath.Join(path, lockFile))
		repos = append(repos, repo{
			Name:     e.Name(),
			URL:      inputURL,
			inputs:   info.inputs,
			modified: info.modified,
			hasPkgs:  info.hasPkgs,
			stable:   stable,
		})
	}
	return repos, envs, nil
}

func repoURL(ctx context.Context, base, name, path, real string) (string, bool) {
	if base != "" {
		if rev, ok := cleanRev(ctx, path); ok {
			basePath := filepath.Join(base, name)
			if resolved, err := filepath.EvalSymlinks(basePath); err == nil {
				basePath = resolved
			}
			u := url.URL{Scheme: "git+file", Path: basePath}
			q := u.Query()
			q.Set("rev", rev)
			u.RawQuery = q.Encode()
			return u.String(), true
		}
	}
	return (&url.URL{Scheme: "git+file", Path: real}).String(), false
}

func cleanRev(ctx context.Context, path string) (string, bool) {
	cmd := exec.CommandContext(ctx, "git", "-C", path, "status", "--porcelain")
	out, err := cmd.Output()
	if err != nil || len(bytes.TrimSpace(out)) > 0 {
		return "", false
	}
	cmd = exec.CommandContext(ctx, "git", "-C", path, "rev-parse", "HEAD")
	out, err = cmd.Output()
	if err != nil {
		return "", false
	}
	rev := strings.TrimSpace(string(out))
	if rev == "" {
		return "", false
	}
	return rev, true
}

func readLock(path string) lockInfo {
	data, err := os.ReadFile(path)
	if err != nil {
		return lockInfo{}
	}
	var lock struct {
		Root  string `json:"root"`
		Nodes map[string]struct {
			Inputs map[string]json.RawMessage `json:"inputs"`
			Locked struct {
				LastModified int64 `json:"lastModified"`
			} `json:"locked"`
		} `json:"nodes"`
	}
	if err := json.Unmarshal(data, &lock); err != nil {
		return lockInfo{}
	}
	root, ok := lock.Nodes[lock.Root]
	if !ok {
		return lockInfo{}
	}
	info := lockInfo{}
	for name := range root.Inputs {
		info.inputs = append(info.inputs, name)
	}
	sort.Strings(info.inputs)
	var node string
	if err := json.Unmarshal(root.Inputs["nixpkgs"], &node); err != nil {
		return info
	}
	n, ok := lock.Nodes[node]
	if !ok {
		return info
	}
	info.modified = n.Locked.LastModified
	info.hasPkgs = true
	return info
}

var dotenvLine = regexp.MustCompile(`^\s*(dotenv_if_exists|dotenv)(?:\s+(\S+))?\s*$`)

func dotenvs(name, path string) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var lines []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		m := dotenvLine.FindStringSubmatch(sc.Text())
		if m == nil {
			continue
		}
		file := m[2]
		if file == "" {
			file = ".env"
		}
		if filepath.IsAbs(file) {
			lines = append(lines, "dotenv_if_exists "+shellQuote(file))
			continue
		}
		lines = append(lines, "dotenv_if_exists "+shellQuote(filepath.Join(name, file)))
	}
	return lines
}

var flakeTmpl = template.Must(template.New("flake").Funcs(template.FuncMap{"nix": nixString}).Parse(`{
  inputs = {
{{- range .Repos}}
    {{nix .Name}} = {
      url = {{nix .URL}};
{{- range .Follows}}
      inputs.{{.Name}}.follows = {{nix .Target}};
{{- end}}
    };
{{- end}}
  };

  outputs = { self, ... }@inputs:
    let
      nixpkgs = inputs.{{nix .Primary}}.inputs.nixpkgs;
      lib = nixpkgs.lib;
      repos = lib.attrValues (removeAttrs inputs [ "self" ]);
      shells = system: lib.concatMap (r: lib.optional (r ? devShells.${system}.default) r.devShells.${system}.default) repos;
    in
    {
      devShells = lib.genAttrs [ {{range .Systems}}{{nix .}} {{end}}] (system: {
        default = nixpkgs.legacyPackages.${system}.mkShell { inputsFrom = shells system; };
      });
    };
}
`))

func renderFlake(repos []repo, primary string) ([]byte, error) {
	var buf bytes.Buffer
	err := flakeTmpl.Execute(&buf, struct {
		Repos   []repo
		Primary string
		Systems []string
	}{repos, primary, systems})
	return buf.Bytes(), err
}

func renderEnvrc(repos []repo, envs []string, refresh string) []byte {
	var b strings.Builder
	inputs := []string{envrcFile, FlakeDir + "/" + flakeFile}
	for _, r := range repos {
		q := shellQuote(r.Name)
		b.WriteString("watch_file " + q + "/" + flakeFile + " " + q + "/" + lockFile + "\n")
		inputs = append(inputs, q+"/"+flakeFile, q+"/"+lockFile)
	}
	if len(repos) > 0 {
		lock := FlakeDir + "/" + lockFile
		b.WriteString("for f in " + strings.Join(inputs, " ") + "; do\n")
		b.WriteString("  if [[ ! -e " + lock + " || $f -nt " + lock + " ]]; then\n")
		if refresh != "" {
			b.WriteString("    " + refresh + "\n")
		}
		b.WriteString("    if [[ ! -e " + lock + " || " + FlakeDir + "/" + flakeFile + " -nt " + lock + " || $f -nt " + lock + " ]]; then\n")
		b.WriteString("      nix flake update --flake ./" + FlakeDir + " && touch " + lock + "\n")
		b.WriteString("      if [[ -f " + FlakeDir + "/" + cacheFile + " ]]; then\n")
		b.WriteString("        cache=$(cat " + FlakeDir + "/" + cacheFile + ")\n")
		b.WriteString("        mkdir -p \"$(dirname \"$cache\")\" && cp " + lock + " \"$cache\"\n")
		b.WriteString("      fi\n")
		if refresh != "" {
			b.WriteString("      " + refresh + "\n")
		}
		b.WriteString("    fi\n")
		b.WriteString("    break\n")
		b.WriteString("  fi\n")
		b.WriteString("done\n")
		b.WriteString("use flake ./" + FlakeDir + "\n")
	}
	for _, l := range envs {
		b.WriteString(l + "\n")
	}
	return []byte(b.String())
}

func nixString(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `${`, `\${`)
	return `"` + r.Replace(s) + `"`
}

var shellSafe = regexp.MustCompile(`^[A-Za-z0-9_./-]+$`)

func shellQuote(s string) string {
	if shellSafe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func definesShell(path string) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	data, err := os.ReadFile(path)
	return err == nil && bytes.Contains(data, []byte("devShell"))
}

func writeFileIfChanged(path string, data []byte) (bool, error) {
	if cur, err := os.ReadFile(path); err == nil && bytes.Equal(cur, data) {
		return false, nil
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return false, err
	}
	return true, nil
}
