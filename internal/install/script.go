package install

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Rethunk-Tech/deckhand/internal/tools"
)

// maxScript bounds a downloaded installer; the largest known is under 100 KiB.
const maxScript = 4 << 20

var ansi = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)

// script downloads a maker's installer whole into a private directory, then runs it as the user
// with no terminal, so it cannot prompt.
func script(ctx context.Context, o Options, out *reporter, name string, t tools.Install) error {
	if !strings.HasPrefix(t.Script, "https://") {
		return errors.New("an installer script must be an https URL")
	}
	body, err := o.Fetch(ctx, t.Script)
	if err != nil {
		return err
	}
	defer func() { _ = body.Close() }()
	src, err := io.ReadAll(io.LimitReader(body, maxScript+1))
	if err != nil {
		return fmt.Errorf("download %s: %w", t.Script, err)
	}
	first, _, _ := bytes.Cut(src, []byte("\n"))
	if len(src) > maxScript || !bytes.HasPrefix(first, []byte("#!")) {
		return fmt.Errorf("%s did not serve a script", t.Script)
	}
	shell := "sh"
	if bytes.Contains(first, []byte("bash")) {
		shell = "bash"
	}
	cache := filepath.Join(o.Home, ".cache", "deckhand")
	if err := os.MkdirAll(cache, 0o700); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(cache, "install-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	file := filepath.Join(tmp, "install.sh")
	if err := os.WriteFile(file, src, 0o600); err != nil {
		return err
	}
	return runScript(ctx, out, name, t, shell, file, o.Home)
}

func runScript(ctx context.Context, out *reporter, name string, t tools.Install, shell, file, home string) error {
	cmd := exec.CommandContext(ctx, shell, append([]string{file}, t.Args...)...) //nolint:gosec // G204: the installer the user asked for, from a built-in or their own config
	cmd.Dir = filepath.Dir(file)
	cmd.Env = append(os.Environ(), "HOME="+home)
	cmd.Env = append(cmd.Env, t.Env...)
	ownSession(cmd)
	cmd.WaitDelay = 5 * time.Second
	r, w := io.Pipe()
	cmd.Stdout, cmd.Stderr = w, w
	var log strings.Builder
	read := make(chan struct{})
	go func() {
		defer close(read)
		lines := bufio.NewScanner(r)
		for lines.Scan() {
			// A progress bar redraws with \r: keep what it ended on.
			line := strings.TrimRight(ansi.ReplaceAllString(lines.Text(), ""), "\r ")
			line = line[strings.LastIndexByte(line, '\r')+1:]
			log.WriteString(line + "\n")
			if out.json {
				out.progress(name, line)
			}
		}
		_, _ = io.Copy(io.Discard, r)
	}()
	err := cmd.Run()
	_ = w.Close()
	<-read
	if ctx.Err() != nil {
		err = fmt.Errorf("the installer ran out of time: %w", ctx.Err())
	}
	if err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		if !out.json {
			out.log(name, log.String())
		}
		return fmt.Errorf("installer %s: %w", t.Script, err)
	}
	return nil
}
