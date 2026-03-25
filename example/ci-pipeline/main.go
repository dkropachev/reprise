// Example build script using reprise
package main

import (
	"fmt"
	"os"
	"os/exec"

	"github.com/dkropachev/ai-planner/reprise"
)

func main() {
	reprise.Main(
		reprise.Task("deps", "Download dependencies", Deps),
		reprise.Task("generate", "Run code generation", Generate).DependsOn("deps"),
		reprise.Task("build", "Build all services", Build).DependsOn("generate"),
		reprise.Task("test", "Run tests", Test).DependsOn("build"),
		reprise.Task("deploy", "Deploy to environments", Deploy).DependsOn("test"),
		reprise.Task("clean", "Remove artifacts and reset", Clean),
	)
}

func Deps() error {
	return reprise.Run(func() error {
		return sh("go", "mod", "download")
	})
}

func Generate() error {
	return reprise.Run(func() error {
		return sh("go", "generate", "./...")
	})
}

func Build() error {
	for svc := range reprise.V("api", "worker", "gateway") {
		if err := reprise.Run(func() error {
			return sh("go", "build", "-o", "bin/"+svc, "./cmd/"+svc)
		}); err != nil {
			return err
		}
	}
	return nil
}

func Test() error {
	return reprise.Run(func() error {
		return sh("go", "test", "-v", "./...")
	})
}

func Deploy() error {
	for env := range reprise.V("staging", "production") {
		if err := reprise.Run(func() error {
			return sh("kubectl", "apply", "-f", "k8s/"+env+"/")
		}); err != nil {
			return err
		}
	}
	return nil
}

func Clean() error {
	if err := reprise.Reset(); err != nil {
		return fmt.Errorf("failed to reset checkpoints: %w", err)
	}
	return sh("rm", "-rf", "bin/")
}

func sh(cmd string, args ...string) error {
	c := exec.Command(cmd, args...)
	c.Stdout = os.Stdout
	c.Stderr = os.Stderr
	return c.Run()
}
