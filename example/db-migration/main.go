// Example database migration runner with reprise checkpointing
//
// This example demonstrates using reprise for database migrations where
// each migration should only run once, even if the process is interrupted.
//
// Usage:
//
//	go run . migrate    # Run all pending migrations
//	go run . rollback   # Rollback last migration
//	go run . status     # Show migration status
package main

import (
	"fmt"
	"os"
	"time"

	"github.com/dkropachev/ai-planner/reprise"
)

// Migration represents a database migration
type Migration struct {
	Version     string
	Description string
	Up          func() error
	Down        func() error
}

// Define migrations in order
var migrations = []Migration{
	{
		Version:     "001",
		Description: "Create users table",
		Up: func() error {
			fmt.Println("  Creating users table...")
			time.Sleep(100 * time.Millisecond) // Simulate DB work
			return nil
		},
		Down: func() error {
			fmt.Println("  Dropping users table...")
			return nil
		},
	},
	{
		Version:     "002",
		Description: "Create posts table",
		Up: func() error {
			fmt.Println("  Creating posts table...")
			time.Sleep(100 * time.Millisecond)
			return nil
		},
		Down: func() error {
			fmt.Println("  Dropping posts table...")
			return nil
		},
	},
	{
		Version:     "003",
		Description: "Add email column to users",
		Up: func() error {
			fmt.Println("  Adding email column to users...")
			time.Sleep(100 * time.Millisecond)
			return nil
		},
		Down: func() error {
			fmt.Println("  Removing email column from users...")
			return nil
		},
	},
	{
		Version:     "004",
		Description: "Create comments table",
		Up: func() error {
			fmt.Println("  Creating comments table...")
			time.Sleep(100 * time.Millisecond)
			return nil
		},
		Down: func() error {
			fmt.Println("  Dropping comments table...")
			return nil
		},
	},
	{
		Version:     "005",
		Description: "Add indexes for performance",
		Up: func() error {
			fmt.Println("  Creating indexes...")
			time.Sleep(200 * time.Millisecond) // Indexes take longer
			return nil
		},
		Down: func() error {
			fmt.Println("  Dropping indexes...")
			return nil
		},
	},
}

func main() {
	// Use file storage to track which migrations have run
	storage, err := reprise.NewFileStorage(".migrations.json",
		reprise.WithBatchWrites(),
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to create storage: %v\n", err)
		os.Exit(1)
	}
	defer storage.Close()

	r := reprise.New(storage)
	r.SetVerbose(true)

	r.Main(
		r.Task("migrate", "Run all pending migrations", func() error {
			return Migrate(r)
		}),
		r.Task("status", "Show migration status", func() error {
			return Status(r)
		}),
	)
}

// Migrate runs all pending migrations
func Migrate(r *reprise.Reprise) error {
	fmt.Printf("Running %d migrations...\n\n", len(migrations))

	// Use SliceBy with version as the stable key
	// This ensures each migration is only run once
	for m := range reprise.SliceBy(r, migrations, func(m Migration) string {
		return m.Version
	}) {
		if err := r.Run(func() error {
			fmt.Printf("[%s] %s\n", m.Version, m.Description)
			if err := m.Up(); err != nil {
				return fmt.Errorf("migration %s failed: %w", m.Version, err)
			}
			fmt.Printf("[%s] Done\n\n", m.Version)
			return nil
		}); err != nil {
			return err
		}
	}

	fmt.Println("All migrations completed successfully!")
	return nil
}

// Status shows which migrations have run
func Status(r *reprise.Reprise) error {
	fmt.Println("Migration Status:")
	fmt.Println("=================")

	// Check storage for each migration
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

	for _, m := range migrations {
		// Check if this migration's checkpoint exists
		key := fmt.Sprintf("[%s]#0", m.Version)
		status := "pending"
		if keySet[key] {
			status = "applied"
		}
		fmt.Printf("  [%s] %-30s %s\n", m.Version, m.Description, status)
	}

	return nil
}
