// Package config provides configuration parsing for Simple Platform projects.
// It handles loading various configuration files, such as simple.scl and .env.
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"simple-cli/internal/home"
	"strings"

	"github.com/joho/godotenv"
)

// SimpleSCL represents the parsed structure of a simple.scl configuration file.
// It contains critical deployment information such as tenant name and environment definitions.
type SimpleSCL struct {
	Tenant       string                  // Tenant name (e.g., "acme")
	Environments map[string]*Environment // Environment configurations keyed by environment name
}

// Environment represents a specific deployment target configuration.
type Environment struct {
	Name     string // Environment name (e.g., "dev", "staging", "prod")
	Endpoint string // Base endpoint URL (e.g., "acme-dev.on.simple.dev") (can be $ENV_VAR)
	APIKey   string // API key for authentication (usually a $ENV_VAR reference)
}

// DevOpsEndpoint returns the WebSocket URL for the DevOps control plane.
// Format: wss://devops.<endpoint>/socket/websocket
func (e *Environment) DevOpsEndpoint() string {
	return fmt.Sprintf("devops.%s", e.Endpoint)
}

// IdentityEndpoint returns the HTTP URL for the Identity/Auth service.
// Format: identity.<endpoint>
func (e *Environment) IdentityEndpoint() string {
	return fmt.Sprintf("identity.%s", e.Endpoint)
}

// SCLParser abstracts the underlying SCL parsing logic.
// This interface allows for mocking the external 'scl-parser' CLI tool during tests.
type SCLParser interface {
	Parse(path string) ([]SCLBlock, error)
}

// DefaultSCLParser is the production implementation of SCLParser.
// It shells out to the 'scl-parser' binary to parse SCL files into JSON.
type DefaultSCLParser struct {
	ParserPath string
}

// SCLBlock represents a node in the SCL Abstract Syntax Tree (AST).
// The scl-parser tool outputs a flat list of these blocks.
// Types:
//   - "kv" (key-value): A simple property (Key=Value).
//   - "block": A nested structure (Key { ... Children ... }).
type SCLBlock struct {
	Type     string      `json:"type"`     // "kv" or "block"
	Key      string      `json:"key"`      // Identifier (e.g., "tenant", "env")
	Name     any         `json:"name"`     // Names can be strings or compound record identifiers.
	KeyLoc   SCLLocation `json:"key_loc"`  // Source location for the block kind.
	NameLoc  SCLLocation `json:"name_loc"` // Source location for the block name.
	Value    any         `json:"value"`    // Value for KV types
	Children []SCLBlock  `json:"children"` // Child nodes for block types
}

// requireStringNames refuses a block anywhere in simple.scl whose name is not
// a string. Block names became `any` so lint can read compound record names;
// before that, decoding refused such a name at any depth, and simple.scl must
// keep being refused the same way.
func requireStringNames(blocks []SCLBlock) error {
	for _, block := range blocks {
		if block.Name != nil {
			if _, ok := block.Name.(string); !ok {
				if block.Key == "env" {
					return fmt.Errorf("environment name must be a string")
				}
				return fmt.Errorf("SCL block %q name must be a string", block.Key)
			}
		}
		if err := requireStringNames(block.Children); err != nil {
			return err
		}
	}
	return nil
}

// SCLLocation is a one-based line and column reported by scl-parser.
type SCLLocation struct {
	Line int `json:"line"`
	Col  int `json:"col"`
}

// Parse executes the scl-parser CLI tool against the given file path.
// It returns the AST as a slice of SCLBlocks.
func (p *DefaultSCLParser) Parse(path string) ([]SCLBlock, error) {
	output, err := home.ToolOutput(p.ParserPath, path)
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			return nil, fmt.Errorf("scl-parser failed: %s", string(exitErr.Stderr))
		}
		return nil, fmt.Errorf("scl-parser execution failed: %w", err)
	}

	var blocks []SCLBlock
	if err := json.Unmarshal(output, &blocks); err != nil {
		return nil, fmt.Errorf("failed to parse scl-parser output: %w", err)
	}

	return blocks, nil
}

// Loader is responsible for discovering, reading, and parsing config files.
type Loader struct {
	Parser     SCLParser
	FileReader func(path string) ([]byte, error)
	// Warn receives problems that do not stop the load, such as a .env file
	// that fails to parse. Nil writes them to stderr. A command drawing a
	// live progress view sets it: a stray write to the terminal would land
	// in the middle of the frame and be painted over.
	Warn func(msg string)
}

// NewLoader creates a new Loader instance.
// parserPath is the absolute path to the scl-parser binary.
func NewLoader(parserPath string) *Loader {
	return &Loader{
		Parser:     &DefaultSCLParser{ParserPath: parserPath},
		FileReader: os.ReadFile,
	}
}

// LoadSimpleSCL loads and parses 'simple.scl' from the specified directory.
// It also attempts to load a '.env' file if present to populate environment variables.
func (l *Loader) LoadSimpleSCL(dir string) (*SimpleSCL, error) {
	path := filepath.Join(dir, "simple.scl")

	// Check if file exists
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("simple.scl not found in %s", dir)
		}
		return nil, fmt.Errorf("cannot access simple.scl: %w", err)
	}

	// Try to load .env file if it exists, but don't fail if it's missing or invalid
	envPath := filepath.Join(dir, ".env")
	if _, err := os.Stat(envPath); err == nil {
		if err := godotenv.Load(envPath); err != nil {
			l.warn(fmt.Sprintf("warning: failed to load .env file %s, continuing without it: %v", envPath, err))
		}
	}

	// Parse SCL file to JSON AST
	blocks, err := l.Parser.Parse(path)
	if err != nil {
		return nil, err
	}

	return extractConfig(blocks)
}

func (l *Loader) warn(msg string) {
	if l.Warn != nil {
		l.Warn(msg)
		return
	}
	fmt.Fprintln(os.Stderr, msg)
}

// GetEnv retrieves the configuration for a named environment.
// It resolves any environment variables references (starting with $) in values,
// and fails when the API key resolves to nothing.
func (s *SimpleSCL) GetEnv(name string) (*Environment, error) {
	resolved, err := s.LookupEnv(name)
	if err != nil {
		return nil, err
	}

	// Validate API key availability after resolution
	if resolved.APIKey == "" {
		if raw := s.Environments[name].APIKey; strings.HasPrefix(raw, "$") {
			return nil, fmt.Errorf("environment variable %s not set", strings.TrimPrefix(raw, "$"))
		}
		return nil, fmt.Errorf("API key not configured for environment '%s'", name)
	}

	return resolved, nil
}

// LookupEnv is GetEnv without the API key check, for work that never signs
// in, such as a deploy dry run: the key may be unset, and then resolves to
// an empty APIKey.
func (s *SimpleSCL) LookupEnv(name string) (*Environment, error) {
	env, ok := s.Environments[name]
	if !ok {
		return nil, fmt.Errorf("environment '%s' not defined in simple.scl", name)
	}

	// Create a copy to avoid modifying the original during resolution
	return &Environment{
		Name:     env.Name,
		Endpoint: resolveEnvVar(env.Endpoint),
		APIKey:   resolveEnvVar(env.APIKey),
	}, nil
}

// resolveEnvVar checks if a value starts with '$' and substitutes it with the OS environment variable.
// Otherwise, it returns the value as is.
func resolveEnvVar(value string) string {
	if strings.HasPrefix(value, "$") {
		envVar := strings.TrimPrefix(value, "$")
		return os.Getenv(envVar)
	}
	return value
}

// extractConfig transforms the SCL AST into a strongly-typed SimpleSCL struct.
func extractConfig(blocks []SCLBlock) (*SimpleSCL, error) {
	cfg := &SimpleSCL{Environments: make(map[string]*Environment)}

	if err := requireStringNames(blocks); err != nil {
		return nil, err
	}

	for _, block := range blocks {
		switch block.Key {
		case "tenant":
			// tenant is a KV, so Value contains the tenant name
			if s, ok := block.Value.(string); ok {
				cfg.Tenant = s
			}
		case "env":
			// env is a block with Name (the env name) and Children (properties)
			if envName, ok := block.Name.(string); ok && envName != "" {
				env := &Environment{Name: envName}

				for _, child := range block.Children {
					if child.Type == "kv" {
						switch child.Key {
						case "endpoint":
							if s, ok := child.Value.(string); ok {
								env.Endpoint = s
							}
						case "api_key":
							if s, ok := child.Value.(string); ok {
								env.APIKey = s
							}
						}
					}
				}

				if env.Endpoint == "" {
					return nil, fmt.Errorf("environment '%s' missing endpoint", envName)
				}
				if env.APIKey == "" {
					return nil, fmt.Errorf("environment '%s' missing api_key", envName)
				}

				cfg.Environments[envName] = env
			}
		}
	}

	if cfg.Tenant == "" {
		return nil, fmt.Errorf("tenant not defined in simple.scl")
	}

	if len(cfg.Environments) == 0 {
		return nil, fmt.Errorf("no environments defined in simple.scl")
	}

	return cfg, nil
}
