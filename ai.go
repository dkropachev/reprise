package reprise

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

// AIConfig holds configuration for AI execution.
type AIConfig struct {
	// ClaudePath is the path to the Claude CLI executable.
	// If empty, "claude" is used (expects claude in PATH).
	ClaudePath string

	// BaseProfilesPath is the path to base role profiles.
	// If empty, uses ~/.ai-planner/profiles/
	BaseProfilesPath string

	// RepoProfilesPath is the path to repo-specific role overrides.
	// If empty, uses .claude/ai-planner/roles/ relative to WorkDir.
	RepoProfilesPath string

	// WorkDir is the working directory for AI execution.
	// If empty, uses current directory.
	WorkDir string

	// Timeout is the maximum execution time for AI calls.
	// If zero, defaults to 30 minutes.
	Timeout time.Duration

	// SkipPermissions enables --dangerously-skip-permissions flag.
	SkipPermissions bool

	// AllowedTools is a list of tools Claude is allowed to use.
	AllowedTools []string

	// OnOutput is called for each line of output from Claude.
	OnOutput func(line string)
}

// RoleProfile represents a role's prompt configuration.
type RoleProfile struct {
	Role        string                 `yaml:"role"`
	Description string                 `yaml:"description"`
	Prompts     RolePrompts            `yaml:"prompts"`
	Constraints map[string]interface{} `yaml:"constraints,omitempty"`
}

// RolePrompts contains the various prompts for a role.
type RolePrompts struct {
	System      string `yaml:"system"`
	TaskFormat  string `yaml:"task_format,omitempty"`
	Guidelines  string `yaml:"guidelines,omitempty"`
	OutputFormat string `yaml:"output_format,omitempty"`
}

// AIResult represents the result of an AI execution.
type AIResult struct {
	Output   string
	Duration time.Duration
	Err      error
}

var (
	aiConfig   *AIConfig
	aiConfigMu sync.RWMutex

	// profileCache caches loaded profiles
	profileCache   = make(map[string]*RoleProfile)
	profileCacheMu sync.RWMutex
)

// ConfigureAI sets the global AI configuration.
// Must be called before any AI functions are used.
func ConfigureAI(cfg *AIConfig) {
	aiConfigMu.Lock()
	defer aiConfigMu.Unlock()
	aiConfig = cfg
}

// getAIConfig returns the current AI configuration, with defaults applied.
func getAIConfig() *AIConfig {
	aiConfigMu.RLock()
	cfg := aiConfig
	aiConfigMu.RUnlock()

	if cfg == nil {
		cfg = &AIConfig{}
	}

	// Apply defaults
	result := *cfg
	if result.ClaudePath == "" {
		result.ClaudePath = "claude"
	}
	if result.BaseProfilesPath == "" {
		home, _ := os.UserHomeDir()
		result.BaseProfilesPath = filepath.Join(home, ".ai-planner", "profiles")
	}
	if result.Timeout == 0 {
		result.Timeout = 30 * time.Minute
	}
	if result.WorkDir == "" {
		result.WorkDir, _ = os.Getwd()
	}
	if result.RepoProfilesPath == "" {
		result.RepoProfilesPath = filepath.Join(result.WorkDir, ".claude", "ai-planner", "roles")
	}

	return &result
}

// AI executes an AI task with the specified role and prompt.
// The result is cached using reprise checkpointing.
func AI(role, prompt string) error {
	_, err := DoWith(getDefault(), func() (string, error) {
		return executeAI(context.Background(), role, prompt, nil)
	})
	return err
}

// AICtx executes an AI task with context support.
func AICtx(ctx context.Context, role, prompt string) error {
	_, err := DoWithCtx(getDefault(), ctx, func(ctx context.Context) (string, error) {
		return executeAI(ctx, role, prompt, nil)
	})
	return err
}

// AIWithContext executes an AI task with additional context.
// The context map is formatted and appended to the prompt.
func AIWithContext(role, prompt string, extraCtx map[string]string) error {
	_, err := DoWith(getDefault(), func() (string, error) {
		return executeAI(context.Background(), role, prompt, extraCtx)
	})
	return err
}

// AIResult executes an AI task and returns the output.
func AIWithResult(role, prompt string) (string, error) {
	return DoWith(getDefault(), func() (string, error) {
		return executeAI(context.Background(), role, prompt, nil)
	})
}

// AIWithResultCtx executes an AI task with context and returns the output.
func AIWithResultCtx(ctx context.Context, role, prompt string) (string, error) {
	return DoWithCtx(getDefault(), ctx, func(ctx context.Context) (string, error) {
		return executeAI(ctx, role, prompt, nil)
	})
}

// executeAI performs the actual AI execution.
func executeAI(ctx context.Context, role, prompt string, extraContext map[string]string) (string, error) {
	cfg := getAIConfig()

	// Load role profile
	profile, err := loadProfile(role, cfg)
	if err != nil {
		return "", fmt.Errorf("failed to load profile for role %s: %w", role, err)
	}

	// Build full prompt
	fullPrompt := buildPrompt(profile, prompt, extraContext)

	// Execute Claude
	return executeClaude(ctx, cfg, fullPrompt)
}

// loadProfile loads a role profile, checking repo overrides first.
func loadProfile(role string, cfg *AIConfig) (*RoleProfile, error) {
	cacheKey := fmt.Sprintf("%s:%s:%s", role, cfg.BaseProfilesPath, cfg.RepoProfilesPath)

	profileCacheMu.RLock()
	if cached, ok := profileCache[cacheKey]; ok {
		profileCacheMu.RUnlock()
		return cached, nil
	}
	profileCacheMu.RUnlock()

	// Try repo-specific override first
	repoPath := filepath.Join(cfg.RepoProfilesPath, role+".yaml")
	if profile, err := loadProfileFromFile(repoPath); err == nil {
		// Merge with base profile
		basePath := filepath.Join(cfg.BaseProfilesPath, role+".yaml")
		if baseProfile, baseErr := loadProfileFromFile(basePath); baseErr == nil {
			profile = mergeProfiles(baseProfile, profile)
		}

		profileCacheMu.Lock()
		profileCache[cacheKey] = profile
		profileCacheMu.Unlock()
		return profile, nil
	}

	// Fall back to base profile
	basePath := filepath.Join(cfg.BaseProfilesPath, role+".yaml")
	profile, err := loadProfileFromFile(basePath)
	if err != nil {
		// Create a minimal default profile
		profile = &RoleProfile{
			Role:        role,
			Description: fmt.Sprintf("Default %s role", role),
			Prompts: RolePrompts{
				System: fmt.Sprintf("You are a %s. Complete the requested task.", role),
			},
		}
	}

	profileCacheMu.Lock()
	profileCache[cacheKey] = profile
	profileCacheMu.Unlock()
	return profile, nil
}

// loadProfileFromFile loads a profile from a YAML file.
func loadProfileFromFile(path string) (*RoleProfile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var profile RoleProfile
	if err := yaml.Unmarshal(data, &profile); err != nil {
		return nil, fmt.Errorf("failed to parse profile: %w", err)
	}

	return &profile, nil
}

// mergeProfiles merges an override profile into a base profile.
// Override values take precedence; empty override values preserve base values.
func mergeProfiles(base, override *RoleProfile) *RoleProfile {
	result := *base

	if override.Description != "" {
		result.Description = override.Description
	}

	// Merge prompts (override non-empty values)
	if override.Prompts.System != "" {
		result.Prompts.System = override.Prompts.System
	}
	if override.Prompts.TaskFormat != "" {
		result.Prompts.TaskFormat = override.Prompts.TaskFormat
	}
	if override.Prompts.Guidelines != "" {
		result.Prompts.Guidelines = override.Prompts.Guidelines
	}
	if override.Prompts.OutputFormat != "" {
		result.Prompts.OutputFormat = override.Prompts.OutputFormat
	}

	// Merge constraints
	if result.Constraints == nil {
		result.Constraints = make(map[string]interface{})
	}
	for k, v := range override.Constraints {
		result.Constraints[k] = v
	}

	return &result
}

// buildPrompt constructs the full prompt from profile and user prompt.
func buildPrompt(profile *RoleProfile, userPrompt string, extraContext map[string]string) string {
	var parts []string

	// System prompt
	if profile.Prompts.System != "" {
		parts = append(parts, profile.Prompts.System)
	}

	// Guidelines
	if profile.Prompts.Guidelines != "" {
		parts = append(parts, profile.Prompts.Guidelines)
	}

	// Output format
	if profile.Prompts.OutputFormat != "" {
		parts = append(parts, "## Output Format\n"+profile.Prompts.OutputFormat)
	}

	// Extra context
	if len(extraContext) > 0 {
		var contextParts []string
		contextParts = append(contextParts, "## Context")
		for k, v := range extraContext {
			contextParts = append(contextParts, fmt.Sprintf("- **%s**: %s", k, v))
		}
		parts = append(parts, strings.Join(contextParts, "\n"))
	}

	// User prompt (the task)
	parts = append(parts, "## Task\n"+userPrompt)

	return strings.Join(parts, "\n\n")
}

// executeClaude runs the Claude CLI with the given prompt.
func executeClaude(ctx context.Context, cfg *AIConfig, prompt string) (string, error) {
	// Build command arguments
	args := []string{"--print", "-p", prompt}

	if cfg.SkipPermissions {
		args = append([]string{"--dangerously-skip-permissions"}, args...)
	}

	for _, tool := range cfg.AllowedTools {
		args = append([]string{"--allowedTools", tool}, args...)
	}

	// Create context with timeout
	ctx, cancel := context.WithTimeout(ctx, cfg.Timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, cfg.ClaudePath, args...)
	cmd.Dir = cfg.WorkDir
	cmd.Env = os.Environ()

	// Create pipes for output
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", fmt.Errorf("failed to create stdout pipe: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return "", fmt.Errorf("failed to create stderr pipe: %w", err)
	}

	// Start command
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("failed to start Claude: %w", err)
	}

	// Read output
	var outputBuilder strings.Builder
	outputChan := make(chan string, 100)
	doneChan := make(chan error, 2)

	// Read stdout
	go func() {
		reader := bufio.NewReader(stdout)
		for {
			line, err := reader.ReadString('\n')
			if line != "" {
				outputChan <- line
			}
			if err != nil {
				if err != io.EOF {
					doneChan <- err
				} else {
					doneChan <- nil
				}
				return
			}
		}
	}()

	// Read stderr
	go func() {
		reader := bufio.NewReader(stderr)
		for {
			line, err := reader.ReadString('\n')
			if line != "" && cfg.OnOutput != nil {
				cfg.OnOutput("[stderr] " + line)
			}
			if err != nil {
				if err != io.EOF {
					doneChan <- err
				} else {
					doneChan <- nil
				}
				return
			}
		}
	}()

	// Collect output
	for {
		select {
		case line := <-outputChan:
			outputBuilder.WriteString(line)
			if cfg.OnOutput != nil {
				cfg.OnOutput(line)
			}
		case err := <-doneChan:
			if err != nil {
				return outputBuilder.String(), err
			}
			// Wait for both goroutines
			select {
			case <-doneChan:
			case <-ctx.Done():
				return outputBuilder.String(), ctx.Err()
			}
			goto done
		case <-ctx.Done():
			cmd.Process.Kill()
			return outputBuilder.String(), ctx.Err()
		}
	}

done:
	// Wait for command to finish
	if err := cmd.Wait(); err != nil {
		return outputBuilder.String(), fmt.Errorf("Claude execution failed: %w", err)
	}

	return outputBuilder.String(), nil
}

// ClearProfileCache clears the cached profiles.
// Call this if profile files have changed.
func ClearProfileCache() {
	profileCacheMu.Lock()
	profileCache = make(map[string]*RoleProfile)
	profileCacheMu.Unlock()
}

// ListAvailableRoles returns a list of available role names.
func ListAvailableRoles() []string {
	cfg := getAIConfig()
	roles := make(map[string]bool)

	// Check base profiles
	if entries, err := os.ReadDir(cfg.BaseProfilesPath); err == nil {
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".yaml") {
				roles[strings.TrimSuffix(e.Name(), ".yaml")] = true
			}
		}
	}

	// Check repo profiles
	if entries, err := os.ReadDir(cfg.RepoProfilesPath); err == nil {
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".yaml") {
				roles[strings.TrimSuffix(e.Name(), ".yaml")] = true
			}
		}
	}

	result := make([]string, 0, len(roles))
	for role := range roles {
		result = append(result, role)
	}
	return result
}
