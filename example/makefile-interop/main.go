// Example showing Makefile interoperability with reprise
//
// This example demonstrates how reprise can work alongside Makefiles,
// providing checkpointing for expensive operations while delegating
// to Make for existing build infrastructure.
//
// Usage:
//
//	go run . build     # Build using reprise with Make integration
//	go run . test      # Run tests
//	go run . all       # Build and test
//	go run . --reset   # Force fresh build
package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/dkropachev/ai-planner/reprise"
)

func main() {
	storage, err := reprise.NewFileStorage(".reprise-make.json",
		reprise.WithBatchWrites(),
		reprise.WithFileTracking(), // Invalidate on source changes
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to create storage: %v\n", err)
		os.Exit(1)
	}
	defer storage.Close()

	r := reprise.New(storage)
	r.SetVerbose(true)

	r.Main(
		r.Task("deps", "Install dependencies", func() error {
			return InstallDeps(r)
		}),
		r.Task("generate", "Run code generation", func() error {
			return Generate(r)
		}).DependsOn("deps"),
		r.Task("build", "Build the project", func() error {
			return Build(r)
		}).DependsOn("generate"),
		r.Task("test", "Run tests", func() error {
			return Test(r)
		}).DependsOn("build"),
		r.Task("all", "Build and test everything", func() error {
			fmt.Println("✓ All tasks completed")
			return nil
		}).DependsOn("test"),
	)
}

// InstallDeps installs project dependencies
// This wraps `make deps` with checkpointing
func InstallDeps(r *reprise.Reprise) error {
	return r.Run(func() error {
		fmt.Println("Installing dependencies...")

		// Call make target if Makefile exists, otherwise simulate
		if fileExists("Makefile") {
			return runMake("deps")
		}

		// Simulate dependency installation
		deps := []string{"github.com/pkg/errors", "golang.org/x/sync", "github.com/stretchr/testify"}
		for _, dep := range deps {
			fmt.Printf("  go get %s\n", dep)
			time.Sleep(50 * time.Millisecond)
		}

		return nil
	})
}

// Generate runs code generation
// Uses reprise to checkpoint generated outputs
func Generate(r *reprise.Reprise) error {
	generators := []string{"proto", "mock", "wire"}

	for gen := range r.V(generators...) {
		if err := r.Run(func() error {
			fmt.Printf("Running %s generation...\n", gen)

			// Call make target if available
			if fileExists("Makefile") {
				return runMake("generate-" + gen)
			}

			// Simulate generation
			time.Sleep(100 * time.Millisecond)
			fmt.Printf("  Generated %s files\n", gen)
			return nil
		}); err != nil {
			return err
		}
	}

	return nil
}

// Build compiles the project
func Build(r *reprise.Reprise) error {
	targets := []string{"cmd/server", "cmd/client", "cmd/worker"}

	for target := range r.V(targets...) {
		if err := r.Run(func() error {
			fmt.Printf("Building %s...\n", target)

			// Call make target if available
			if fileExists("Makefile") {
				return runMake(strings.Replace(target, "/", "-", -1))
			}

			// Simulate build
			time.Sleep(150 * time.Millisecond)
			fmt.Printf("  Built bin/%s\n", target[4:]) // Strip "cmd/"
			return nil
		}); err != nil {
			return err
		}
	}

	return nil
}

// Test runs the test suite
func Test(r *reprise.Reprise) error {
	testSuites := []string{"unit", "integration", "e2e"}

	for suite := range r.V(testSuites...) {
		if err := r.Run(func() error {
			fmt.Printf("Running %s tests...\n", suite)

			// Call make target if available
			if fileExists("Makefile") {
				return runMake("test-" + suite)
			}

			// Simulate tests
			time.Sleep(200 * time.Millisecond)
			fmt.Printf("  PASS: %s tests (15 tests)\n", suite)
			return nil
		}); err != nil {
			return err
		}
	}

	return nil
}

// runMake executes a make target
func runMake(target string) error {
	cmd := exec.Command("make", target)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// fileExists checks if a file exists
func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
