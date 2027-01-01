package activities

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"

	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/runner"
)

// A template is read by a process of its own, not by the api: the api's binary,
// started as openplan-api read-template. What reading a template takes is the
// template's to say, and the api serves everyone. The reader has limits of its
// own, and only one sync to lose.

// ReadTemplateSubcommand is how the api's binary is run to read a template:
// openplan-api read-template <clone> <root path> <repository name>. It answers
// on stdout, for the api that started it, and isn't for people.
const ReadTemplateSubcommand = "read-template"

const (
	// maxReaderMemory is the memory a reader may take, beyond what it starts
	// with, some 50 MiB. Public modules of 1.5 MiB take about 100 MiB in all
	// (measured 2027-01-01). One file of some 2.5 MiB can need more than this,
	// well below maxTemplateSourceBytes, and is then invalid; near the limit
	// the same file can pass another time.
	maxReaderMemory = 256 << 20
	// maxReaderStack is enough for some thousand levels of nesting. What fits
	// it here fits the api's own stack, of 1 GB, when the api parses a
	// variable's type again.
	maxReaderStack = 64 << 20
	// readerTimeout is longer than templateFoldersTimeout, which gives up on
	// one question and still answers the others. The slowest of 686 public
	// modules took 0.16 s.
	readerTimeout = 10 * time.Second
	// maxReaderAnswer bounds what the api keeps of a template, and serves.
	maxReaderAnswer = 8 << 20
)

// templateContents is what a sync reads of a template's files.
type templateContents struct {
	Metadata  parsedTemplateMetadata
	Variables []domain.TemplateVariable
	// Folders is what the template is made of (templateFolders), or empty when
	// that can't be told, and FoldersUnknown says why.
	Folders        []string
	FoldersUnknown string
}

// readTemplate reads the template at rootPath of the clone at repoPath, in this
// process. An invalidSync says what is wrong with it.
func readTemplate(ctx context.Context, repoPath, rootPath, repoName string) (templateContents, error) {
	// The template is untrusted and git checks symlinks out as symlinks, so
	// every read goes through an os.Root: a link that leaves the clone fails
	// instead of reading a file on the api host.
	repo, err := os.OpenRoot(repoPath)
	if err != nil {
		return templateContents{}, fmt.Errorf("open cloned repository: %w", err)
	}
	defer repo.Close()
	if err := checkTemplateRoot(repo, rootPath); err != nil {
		return templateContents{}, invalidTemplate(domain.TemplateSyncRootPathNotFound, "root path %q: %v", rootPath, err)
	}
	clone := repo.FS()

	var contents templateContents
	if contents.Metadata, err = readTemplateMetadata(clone, rootPath, repoName); err != nil {
		return templateContents{}, invalidTemplate("", "read template metadata: %v", err)
	}
	if contents.Variables, err = inferTemplateVariables(clone, rootPath); err != nil {
		return templateContents{}, invalidTemplate(domain.TemplateSyncModuleInvalid, "infer template variables: %v", err)
	}
	for _, variable := range contents.Variables {
		switch {
		// tofu refuses these too, and Postgres has an index on the name.
		case !hclsyntax.ValidIdentifier(variable.Name), len(variable.Name) > 1024:
			return templateContents{}, invalidTemplate(domain.TemplateSyncModuleInvalid, "variable %q: its name isn't valid", variable.Name)
		case strings.ContainsRune(variable.TypeExpression, 0):
			return templateContents{}, invalidTemplate(domain.TemplateSyncModuleInvalid, "variable %q: its type holds a NUL character", variable.Name)
		}
		// The api parses it each time someone saves values.
		if len(variable.TypeExpression) > domain.MaxVariableTypeBytes {
			return templateContents{}, invalidTemplate(domain.TemplateSyncModuleInvalid, "variable %q: its type is over %d KiB", variable.Name, domain.MaxVariableTypeBytes>>10)
		}
		// Only to see that it can be done: the api will. In JSON a type is a
		// string, which nothing has parsed yet.
		_, _ = hclsyntax.ParseExpression([]byte(variable.TypeExpression), "type", hcl.InitialPos)
	}
	foldersCtx, stop := context.WithTimeout(ctx, templateFoldersTimeout)
	defer stop()
	if contents.Folders, err = templateFolders(foldersCtx, clone, rootPath); err != nil {
		contents.FoldersUnknown = err.Error()
	}
	return contents, nil
}

// readerAnswer is what a reader writes to stdout: the contents, or why the
// template is invalid.
type readerAnswer struct {
	Contents    templateContents
	Invalid     string                       `json:",omitempty"`
	InvalidCode domain.TemplateSyncErrorCode `json:",omitempty"`
}

// ServeReadTemplate is the reader's process. It answers on stdout and returns
// 0, or says on stderr what kept it from reading and returns 1, which is no
// fault of the template's.
func ServeReadTemplate(args []string, stdout, stderr io.Writer) int {
	if err := serveReadTemplate(args, stdout); err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

func serveReadTemplate(args []string, stdout io.Writer) error {
	if len(args) != 3 {
		return fmt.Errorf("usage: %s <clone> <root path> <repository name>", ReadTemplateSubcommand)
	}
	debug.SetMaxStack(maxReaderStack)
	if err := limitMemory(maxReaderMemory); err != nil {
		return fmt.Errorf("limit the reader's memory: %w", err)
	}
	contents, err := readTemplate(context.Background(), args[0], args[1], args[2])
	answer := readerAnswer{Contents: contents}
	if invalid, ok := errors.AsType[*invalidSync](err); ok {
		answer.Invalid, answer.InvalidCode = storable(invalid.message), invalid.code
	} else if err != nil {
		return err
	}
	encoded, err := json.Marshal(answer)
	if err != nil {
		return fmt.Errorf("encode the template's contents: %w", err)
	}
	if len(encoded) > maxReaderAnswer {
		encoded, err = json.Marshal(readerAnswer{
			Invalid:     fmt.Sprintf("the template's variables and metadata are over %d MiB", maxReaderAnswer>>20),
			InvalidCode: domain.TemplateSyncModuleInvalid,
		})
		if err != nil {
			return err
		}
	}
	_, err = stdout.Write(encoded)
	return err
}

// limitMemory ends this process once it takes more than extra bytes beyond what
// it has now, or sooner if it was started with a lower limit, which it can't
// raise. Collecting garbage gets harder short of that.
func limitMemory(extra uint64) error {
	kib, err := dataKiB()
	if err != nil {
		return err
	}
	var given syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_DATA, &given); err != nil {
		return err
	}
	debug.SetMemoryLimit(int64(extra / 4 * 3)) //nolint:gosec // a constant far below the limit
	limit := min(kib<<10+extra, given.Max)
	return syscall.Setrlimit(syscall.RLIMIT_DATA, &syscall.Rlimit{Cur: limit, Max: limit})
}

// dataKiB is the memory this process has now, as RLIMIT_DATA counts it.
func dataKiB() (uint64, error) {
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0, err
	}
	_, rest, _ := strings.Cut(string(status), "\nVmData:")
	value, _, _ := strings.Cut(rest, " kB")
	kib, err := strconv.ParseUint(strings.TrimSpace(value), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("read VmData: %w", err)
	}
	return kib, nil
}

// templateReader reads templates in processes of their own, one at a time, so
// what they take together is what one may.
type templateReader struct {
	turn       chan struct{}
	timeout    time.Duration
	executable func() (string, error)
}

func newTemplateReader() *templateReader {
	return &templateReader{turn: make(chan struct{}, 1), timeout: readerTimeout, executable: os.Executable}
}

// read is readTemplate in a process of its own. A template that brings that
// process down, or keeps it too long, is invalid: reading it again would most
// likely end the same way.
func (reader *templateReader) read(ctx context.Context, repoPath, rootPath, repoName string) (templateContents, error) {
	select {
	case reader.turn <- struct{}{}:
		defer func() { <-reader.turn }()
	case <-ctx.Done():
		return templateContents{}, ctx.Err()
	}
	executable, err := reader.executable()
	if err != nil {
		return templateContents{}, fmt.Errorf("find the template reader: %w", err)
	}
	limited, stop := context.WithTimeout(ctx, reader.timeout)
	defer stop()
	var stdout, stderr bytes.Buffer
	err = runner.ProcessExecutor{}.Run(limited, "", nil, &stdout, &stderr, executable, ReadTemplateSubcommand, repoPath, rootPath, repoName)
	said := strings.TrimSpace(stderr.String())
	exit, exited := errors.AsType[*exec.ExitError](err)
	switch {
	case ctx.Err() != nil:
		return templateContents{}, ctx.Err()
	case limited.Err() != nil:
		slog.WarnContext(ctx, "a template stopped the process reading it", "reason", "it took too long")
		return templateContents{}, invalidTemplate(domain.TemplateSyncModuleInvalid, "the template's files take too long to read")
	// The reader itself returns 0 or 1. Any other code is the Go runtime's, of
	// a process that couldn't go on. A signal, such as the kernel's when the
	// machine is out of memory, has none, and says nothing of the template.
	case exited && exit.ExitCode() > 1:
		slog.WarnContext(ctx, "a template stopped the process reading it", "reason", fmt.Sprintf("%.300s", said))
		if strings.HasPrefix(said, "panic:") {
			return templateContents{}, invalidTemplate("", "openplan can't read the template's files")
		}
		return templateContents{}, invalidTemplate(domain.TemplateSyncModuleInvalid, "the template's files take too much memory to read")
	case err != nil && said != "":
		return templateContents{}, fmt.Errorf("read the template: %w: %.300s", err, said)
	case err != nil:
		return templateContents{}, fmt.Errorf("read the template: %w", err)
	}
	var answer readerAnswer
	if err := json.Unmarshal(stdout.Bytes(), &answer); err != nil {
		return templateContents{}, fmt.Errorf("decode the template's contents: %w", err)
	}
	if answer.Invalid != "" {
		return templateContents{}, invalidTemplate(answer.InvalidCode, "%s", answer.Invalid)
	}
	return answer.Contents, nil
}
