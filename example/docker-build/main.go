// Example multi-stage Docker build pipeline with reprise checkpointing
//
// This example demonstrates using reprise for a multi-stage container build
// where each stage is checkpointed. If the build fails partway through,
// re-running will skip completed stages.
//
// Usage:
//
//	go run . build      # Build and push the container
//	go run . clean      # Remove build artifacts
//	go run . status     # Show build status
package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/dkropachev/ai-planner/reprise"
)

// BuildConfig holds the configuration for the build
type BuildConfig struct {
	ImageName    string
	ImageTag     string
	Registry     string
	Dockerfile   string
	Context      string
	BuildArgs    map[string]string
	Platforms    []string // for multi-platform builds
	CacheEnabled bool
}

var config = BuildConfig{
	ImageName:    "myapp",
	ImageTag:     "latest",
	Registry:     "docker.io/myuser",
	Dockerfile:   "Dockerfile",
	Context:      ".",
	BuildArgs:    map[string]string{"GO_VERSION": "1.23"},
	Platforms:    []string{"linux/amd64", "linux/arm64"},
	CacheEnabled: true,
}

// Stage represents a build stage
type Stage struct {
	Name        string
	Description string
	Run         func() error
}

func main() {
	storage, err := reprise.NewFileStorage(".docker-build.json",
		reprise.WithBatchWrites(),
		reprise.WithCompression(1024),
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to create storage: %v\n", err)
		os.Exit(1)
	}
	defer storage.Close()

	r := reprise.New(storage)
	r.SetVerbose(true)

	r.Main(
		r.Task("build", "Build and push container image", func() error {
			return Build(r)
		}),
		r.Task("clean", "Remove build artifacts", func() error {
			return Clean(r)
		}),
		r.Task("status", "Show build status", func() error {
			return Status(r)
		}),
	)
}

// Build executes the multi-stage Docker build pipeline
func Build(r *reprise.Reprise) error {
	stages := []Stage{
		{
			Name:        "validate",
			Description: "Validate Dockerfile and context",
			Run:         validateDockerfile,
		},
		{
			Name:        "lint",
			Description: "Lint Dockerfile with hadolint",
			Run:         lintDockerfile,
		},
		{
			Name:        "build-base",
			Description: "Build base image layer",
			Run: func() error {
				return buildStage("base")
			},
		},
		{
			Name:        "build-deps",
			Description: "Build dependencies layer",
			Run: func() error {
				return buildStage("deps")
			},
		},
		{
			Name:        "build-app",
			Description: "Build application layer",
			Run: func() error {
				return buildStage("app")
			},
		},
		{
			Name:        "test",
			Description: "Run container tests",
			Run:         runContainerTests,
		},
		{
			Name:        "scan",
			Description: "Scan image for vulnerabilities",
			Run:         scanImage,
		},
		{
			Name:        "push",
			Description: "Push image to registry",
			Run:         pushImage,
		},
	}

	fmt.Printf("Building %s/%s:%s\n\n", config.Registry, config.ImageName, config.ImageTag)

	// Use SliceBy with stage name as the stable key
	for stage := range reprise.SliceBy(r, stages, func(s Stage) string {
		return s.Name
	}) {
		if err := r.Run(func() error {
			fmt.Printf("=== Stage: %s ===\n", stage.Name)
			fmt.Printf("    %s\n", stage.Description)

			start := time.Now()
			if err := stage.Run(); err != nil {
				return fmt.Errorf("stage %s failed: %w", stage.Name, err)
			}
			fmt.Printf("    Completed in %v\n\n", time.Since(start).Round(time.Millisecond))
			return nil
		}); err != nil {
			return err
		}
	}

	fmt.Println("✓ Build completed successfully!")
	return nil
}

func validateDockerfile() error {
	// Simulate Dockerfile validation
	fmt.Println("    Checking Dockerfile syntax...")
	time.Sleep(100 * time.Millisecond)

	// Check if Dockerfile exists (for demo, we just simulate)
	fmt.Println("    Checking build context...")
	time.Sleep(50 * time.Millisecond)

	return nil
}

func lintDockerfile() error {
	// Simulate hadolint (in real usage: exec.Command("hadolint", config.Dockerfile))
	fmt.Println("    Running hadolint...")
	time.Sleep(150 * time.Millisecond)

	// Report some warnings (simulated)
	fmt.Println("    [WARN] DL3008: Pin versions in apt get install")
	fmt.Println("    [INFO] DL3018: Pin versions in apk add")

	return nil
}

func buildStage(stageName string) error {
	// Simulate building a Docker stage
	fmt.Printf("    Building stage '%s'...\n", stageName)

	// In real usage, this would be:
	// args := []string{"build", "--target", stageName, "-t", tempTag, config.Context}
	// cmd := exec.Command("docker", args...)

	// Simulate build time based on stage
	switch stageName {
	case "base":
		time.Sleep(200 * time.Millisecond)
		fmt.Println("    Layer: FROM golang:1.23-alpine")
	case "deps":
		time.Sleep(300 * time.Millisecond)
		fmt.Println("    Layer: RUN go mod download")
		fmt.Println("    Layer: go mod download (47 packages)")
	case "app":
		time.Sleep(400 * time.Millisecond)
		fmt.Println("    Layer: COPY . .")
		fmt.Println("    Layer: RUN go build -o /app")
	}

	return nil
}

func runContainerTests() error {
	// Simulate running container tests
	fmt.Println("    Starting test container...")
	time.Sleep(100 * time.Millisecond)

	tests := []string{"health-check", "api-smoke", "integration"}
	for _, test := range tests {
		fmt.Printf("    Running test: %s...\n", test)
		time.Sleep(100 * time.Millisecond)
	}

	fmt.Println("    All tests passed (3/3)")
	return nil
}

func scanImage() error {
	// Simulate vulnerability scanning (e.g., trivy, snyk)
	fmt.Println("    Scanning image for vulnerabilities...")
	time.Sleep(300 * time.Millisecond)

	fmt.Println("    Scan results:")
	fmt.Println("      CRITICAL: 0")
	fmt.Println("      HIGH:     0")
	fmt.Println("      MEDIUM:   2")
	fmt.Println("      LOW:      5")
	fmt.Println("    No blocking vulnerabilities found")

	return nil
}

func pushImage() error {
	fullImage := fmt.Sprintf("%s/%s:%s", config.Registry, config.ImageName, config.ImageTag)

	// Simulate pushing to registry
	fmt.Printf("    Pushing %s...\n", fullImage)
	time.Sleep(500 * time.Millisecond)

	// Simulate multi-platform manifest
	for _, platform := range config.Platforms {
		fmt.Printf("    Pushed manifest for %s\n", platform)
		time.Sleep(100 * time.Millisecond)
	}

	fmt.Printf("    Image pushed: %s\n", fullImage)
	return nil
}

// Clean removes build artifacts
func Clean(r *reprise.Reprise) error {
	fmt.Println("Cleaning build artifacts...")

	// Remove checkpoint file
	if err := r.Reset(); err != nil {
		fmt.Printf("Warning: failed to reset checkpoints: %v\n", err)
	}

	// In real usage, also clean Docker:
	// exec.Command("docker", "image", "prune", "-f").Run()
	// exec.Command("docker", "builder", "prune", "-f").Run()

	fmt.Println("✓ Cleanup complete")
	return nil
}

// Status shows which stages have completed
func Status(r *reprise.Reprise) error {
	fmt.Println("Build Status:")
	fmt.Println("=============")

	storage := r.GetStorage()
	inspectable, ok := storage.(reprise.InspectableStorage)
	if !ok {
		return fmt.Errorf("storage does not support inspection")
	}

	keys := inspectable.ListKeys()
	keySet := make(map[string]bool)
	for _, k := range keys {
		keySet[k] = true
	}

	stages := []string{"validate", "lint", "build-base", "build-deps", "build-app", "test", "scan", "push"}

	for _, stage := range stages {
		// Check if this stage's checkpoint exists
		// The key format from SliceBy is [stage_name]#0
		status := "⏳ pending"
		for key := range keySet {
			if strings.HasPrefix(key, "["+stage+"]") {
				status = "✓ completed"
				break
			}
		}
		fmt.Printf("  %-12s %s\n", stage, status)
	}

	return nil
}

// runCommand is a helper that runs a command and returns its output
func runCommand(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%s failed: %w\nOutput: %s", name, err, output)
	}
	return string(output), nil
}
