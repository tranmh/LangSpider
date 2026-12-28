package ask

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	cliID        = "claude-cli"
	maxCLIOutput = 4 << 20
)

// claudeCLI runs the claude command of the user, who has logged in with it.
type claudeCLI struct {
	model   string
	timeout time.Duration
}

// NewClaudeCLI returns the provider for the installed claude command. Without a
// model the command uses its default.
func NewClaudeCLI(model string, timeout time.Duration) Provider {
	return &claudeCLI{model, timeout}
}

func (c *claudeCLI) ID() string    { return cliID }
func (c *claudeCLI) Label() string { return "Claude CLI" }
func (c *claudeCLI) Model() string { return c.model }

func (c *claudeCLI) Available() *Error {
	if _, err := exec.LookPath("claude"); err != nil {
		return errorf(CodeUnavailable, "Install Claude Code, run claude once to log in, and restart LangSpider if it does not see the command.",
			"The claude command is not on the PATH of the LangSpider server.")
	}
	return nil
}

// cliFlags make claude answer a prompt from stdin and nothing else. The prompt
// has names from repos that nobody vouches for, so the model must not be able to
// act on what they say.
var cliFlags = []string{
	"--print", "--output-format", "json",
	"--tools", "", // no built-in tools
	"--strict-mcp-config",   // no MCP servers, as none are given
	"--restricted",          // again no tools that run code, and no settings files
	"--setting-sources", "", // no settings, and so no hooks, plugins or memory files
	"--disable-slash-commands",                                     // no skills
	"--no-chrome",                                                  // no browser
	"--permission-mode", "dontAsk", "--permission-prompts", "none", // deny whatever would need a permission
	"--no-session-persistence",
}

// cliEnv is what claude needs of the environment. In particular it does not get
// ANTHROPIC_API_KEY, which would silently bill the API instead of using the login,
// nor the password of the database.
var cliEnv = []string{
	"HOME", "PATH", "USER", "LOGNAME", "LANG", "LC_ALL", "TMPDIR", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME", "CLAUDE_CONFIG_DIR",
	"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy", "SSL_CERT_FILE", "SSL_CERT_DIR", "NODE_EXTRA_CA_CERTS",
	"USERPROFILE", "APPDATA", "LOCALAPPDATA", "SYSTEMROOT", "TEMP", "TMP",
}

func (c *claudeCLI) Generate(ctx context.Context, system string, messages []Message) (*Reply, error) {
	if err := c.Available(); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "langspider-ask-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	work, systemFile := filepath.Join(dir, "empty"), filepath.Join(dir, "system.txt")
	if err := errors.Join(os.Mkdir(work, 0o700), os.WriteFile(systemFile, []byte(system), 0o600)); err != nil {
		return nil, err
	}

	run, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	args := append(slices.Clone(cliFlags), "--system-prompt-file", systemFile)
	if c.model != "" {
		args = append(args, "--model", c.model)
	}
	cmd := exec.CommandContext(run, "claude", args...)
	cmd.Dir = work
	cmd.Env = []string{}
	for _, name := range cliEnv {
		if v, ok := os.LookupEnv(name); ok {
			cmd.Env = append(cmd.Env, name+"="+v)
		}
	}
	cmd.Stdin = strings.NewReader(transcript(messages))
	var stdout, stderr limitedBuffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	ownProcessGroup(cmd)
	cmd.WaitDelay = 2 * time.Second // for a grandchild that keeps the pipes open
	err = cmd.Run()
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case run.Err() != nil:
		return nil, errorf(CodeTimeout, "Try again, or set LANGSPIDER_ASK_TIMEOUT to more.", "Claude did not answer within %v.", c.timeout)
	}
	return parseCLI(stdout.Bytes(), stderr.String(), err)
}

// transcript writes a conversation as one prompt, as the command takes no other.
func transcript(messages []Message) string {
	var b strings.Builder
	for i, m := range messages {
		switch {
		case m.Assistant:
			b.WriteString("\n\n[Your reply]\n\n")
		case i > 0:
			b.WriteString("\n\n[Next message]\n\n")
		}
		b.WriteString(m.Text)
	}
	return b.String()
}

// cliResult is what --output-format json prints. Newer versions may add fields,
// and all but the first two may be missing.
type cliResult struct {
	Type    string  `json:"type"`
	Result  *string `json:"result"`
	IsError bool    `json:"is_error"`
	Status  int     `json:"api_error_status"`
	Cause   string  `json:"api_error"`
	Cost    float64 `json:"total_cost_usd"`
	Usage   struct {
		Input       int64 `json:"input_tokens"`
		CacheWrites int64 `json:"cache_creation_input_tokens"`
		CacheReads  int64 `json:"cache_read_input_tokens"`
		Output      int64 `json:"output_tokens"`
	} `json:"usage"`
	Models map[string]struct {
		Output int64 `json:"outputTokens"`
	} `json:"modelUsage"`
}

func parseCLI(stdout []byte, stderr string, failure error) (*Reply, error) {
	r, ok := findCLIResult(stdout)
	if !ok {
		if strings.Contains(stderr, "unknown option") {
			return nil, errorf(CodeUnavailable, "Run claude update.", "The installed claude command is too old for LangSpider.")
		}
		if failure != nil {
			return nil, errorf(CodeProvider, "Run claude in a terminal to see whether it works.", "The claude command failed (%v).", failure)
		}
		return nil, errorf(CodeProvider, "Run claude in a terminal to see whether it works.", "The claude command answered with something unexpected.")
	}
	if text := strings.TrimSpace(*r.Result); r.IsError || failure != nil {
		return nil, cliError(r, text)
	} else if text == "" {
		return nil, errorf(CodeProvider, "Try again.", "Claude gave an empty answer.")
	}
	reply := &Reply{Text: *r.Result, Usage: Usage{
		InputTokens: r.Usage.Input + r.Usage.CacheWrites + r.Usage.CacheReads, OutputTokens: r.Usage.Output, CostUSD: r.Cost,
	}}
	most := int64(-1)
	for name, m := range r.Models { // a small one may have helped
		if m.Output > most || m.Output == most && name < reply.Model {
			reply.Model, most = name, m.Output
		}
	}
	return reply, nil
}

// findCLIResult looks for the envelope, which may follow lines of other output.
func findCLIResult(stdout []byte) (*cliResult, bool) {
	candidates := append([][]byte{stdout}, bytes.Split(stdout, []byte("\n"))...)
	for _, data := range candidates {
		var r cliResult
		if json.Unmarshal(data, &r) == nil && r.Type == "result" && r.Result != nil {
			return &r, true
		}
	}
	return nil, false
}

func cliError(r *cliResult, text string) *Error {
	text = clip(text, 300)
	switch lower := strings.ToLower(text); {
	case r.Cause == "no_credential", strings.Contains(lower, "/login"), r.Status == 401:
		return errorf(CodeLogin, "Run claude in a terminal on the machine of the LangSpider server and log in with /login.", "The claude command is not logged in.")
	case r.Status == 404:
		return errorf(CodeModel, "Check LANGSPIDER_ASK_MODEL.", "Claude does not know the model, or you have no access to it.")
	case r.Status == 429, strings.Contains(lower, "limit reached"), strings.Contains(lower, "hit your limit"):
		return errorf(CodeLimit, "Wait until the limit resets, or choose another provider.", "The usage limit of your Claude login is reached: %s", text)
	case r.Status >= 500:
		return errorf(CodeProvider, "Try again in a moment.", "Claude is overloaded or has a problem (HTTP %d).", r.Status)
	case text == "":
		return errorf(CodeProvider, "Run claude in a terminal to see whether it works.", "The claude command failed.")
	}
	return errorf(CodeProvider, "Run claude in a terminal to see whether it works.", "The claude command failed: %s", text)
}

// limitedBuffer drops what does not fit.
type limitedBuffer struct{ bytes.Buffer }

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.Buffer.Write(p[:min(len(p), max(0, maxCLIOutput-b.Len()))])
	return len(p), nil
}
