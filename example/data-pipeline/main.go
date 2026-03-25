// Example data processing pipeline using reprise
//
// This example demonstrates how to use reprise for data processing workflows
// where each step may be expensive and you want to resume from failures.
//
// Run with:
//
//	go run . process
//	go run . --dry-run process
//	go run . --reset process
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/dkropachev/ai-planner/reprise"
)

// DataFile represents a file to be processed
type DataFile struct {
	Name string
	Size int64
}

// ProcessedResult represents the result of processing a file
type ProcessedResult struct {
	OriginalName string
	OutputName   string
	ProcessedAt  time.Time
	RecordCount  int
}

func main() {
	// Use file storage so checkpoints persist across runs
	storage, err := reprise.NewFileStorage(".data-pipeline.json",
		reprise.WithBatchWrites(), // Batch writes for performance
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to create storage: %v\n", err)
		os.Exit(1)
	}
	defer storage.Close()

	r := reprise.New(storage)
	r.SetVerbose(true)

	// Register progress hook for monitoring
	r.OnProgress(func(p reprise.Progress) {
		if p.Current != "" {
			fmt.Printf("  [%d/%d] %s\n", p.Completed+1, p.Total, p.Current)
		}
	})

	r.Main(
		r.Task("discover", "Discover input files", func() error { return Discover(r) }),
		r.Task("validate", "Validate input files", func() error { return Validate(r) }).DependsOn("discover"),
		r.Task("process", "Process all files", func() error { return Process(r) }).DependsOn("validate"),
		r.Task("aggregate", "Aggregate results", func() error { return Aggregate(r) }).DependsOn("process"),
		r.Task("report", "Generate report", Report).DependsOn("aggregate"),
		r.Task("cleanup", "Clean up temporary files", Cleanup),
	)
}

// Discover finds all input files to process
func Discover(r *reprise.Reprise) error {
	files, err := reprise.DoWith(r, func() ([]DataFile, error) {
		fmt.Println("Scanning for input files...")

		// Simulate file discovery
		discovered := []DataFile{
			{Name: "sales_2024_q1.csv", Size: 1024000},
			{Name: "sales_2024_q2.csv", Size: 2048000},
			{Name: "sales_2024_q3.csv", Size: 1536000},
			{Name: "inventory_snapshot.csv", Size: 512000},
		}

		time.Sleep(100 * time.Millisecond) // Simulate I/O
		return discovered, nil
	})

	if err != nil {
		return err
	}

	fmt.Printf("Discovered %d files\n", len(files))
	return nil
}

// Validate checks each input file
func Validate(r *reprise.Reprise) error {
	// Get discovered files (would be stored from previous step in real app)
	files := []DataFile{
		{Name: "sales_2024_q1.csv", Size: 1024000},
		{Name: "sales_2024_q2.csv", Size: 2048000},
		{Name: "sales_2024_q3.csv", Size: 1536000},
		{Name: "inventory_snapshot.csv", Size: 512000},
	}

	for file := range reprise.Items(r, files) {
		valid, err := reprise.DoWith(r, func() (bool, error) {
			fmt.Printf("Validating %s...\n", file.Name)
			time.Sleep(50 * time.Millisecond) // Simulate validation

			// Simulate validation logic
			if file.Size > 0 {
				return true, nil
			}
			return false, fmt.Errorf("empty file: %s", file.Name)
		})

		if err != nil {
			return err
		}
		if !valid {
			return fmt.Errorf("validation failed for %s", file.Name)
		}
	}

	fmt.Println("All files validated successfully")
	return nil
}

// Process transforms each file
func Process(r *reprise.Reprise) error {
	files := []DataFile{
		{Name: "sales_2024_q1.csv", Size: 1024000},
		{Name: "sales_2024_q2.csv", Size: 2048000},
		{Name: "sales_2024_q3.csv", Size: 1536000},
		{Name: "inventory_snapshot.csv", Size: 512000},
	}

	var results []ProcessedResult

	for file := range reprise.Items(r, files) {
		result, err := reprise.DoWith(r, func() (ProcessedResult, error) {
			fmt.Printf("Processing %s...\n", file.Name)
			time.Sleep(100 * time.Millisecond) // Simulate processing

			// Simulate processing
			outputName := "processed_" + file.Name
			recordCount := int(file.Size / 100) // Fake record count

			return ProcessedResult{
				OriginalName: file.Name,
				OutputName:   outputName,
				ProcessedAt:  time.Now(),
				RecordCount:  recordCount,
			}, nil
		})

		if err != nil {
			return err
		}

		results = append(results, result)
		fmt.Printf("  -> %s (%d records)\n", result.OutputName, result.RecordCount)
	}

	fmt.Printf("Processed %d files\n", len(results))
	return nil
}

// Aggregate combines all processed results
func Aggregate(r *reprise.Reprise) error {
	return r.Run(func() error {
		fmt.Println("Aggregating results...")
		time.Sleep(200 * time.Millisecond) // Simulate aggregation

		// Simulate creating aggregate output
		aggregate := map[string]interface{}{
			"total_files":   4,
			"total_records": 51200,
			"processed_at":  time.Now(),
		}

		data, _ := json.MarshalIndent(aggregate, "", "  ")
		fmt.Println(string(data))
		return nil
	})
}

// Report generates the final report
func Report() error {
	return reprise.Run(func() error {
		fmt.Println("Generating final report...")
		time.Sleep(100 * time.Millisecond)

		// Simulate report generation
		reportPath := filepath.Join(os.TempDir(), "pipeline_report.json")
		fmt.Printf("Report saved to: %s\n", reportPath)
		return nil
	})
}

// Cleanup removes temporary files
func Cleanup() error {
	if err := reprise.Reset(); err != nil {
		return fmt.Errorf("failed to reset checkpoints: %w", err)
	}
	fmt.Println("Cleaned up temporary files and reset checkpoints")
	return nil
}
