package reprise

import (
	"flag"
	"fmt"
	"os"
	"sort"
)

// Main parses CLI args and runs the requested task
func (r *Reprise) Main(tasks ...*TaskDef) {
	// Register all tasks, checking for duplicates
	r.mu.Lock()
	for _, t := range tasks {
		if _, ok := r.tasks[t.Name]; ok {
			fmt.Fprintf(os.Stderr, "Warning: task %q registered multiple times (overwriting previous definition)\n", t.Name)
		}
		r.tasks[t.Name] = t
		t.r = r
	}

	// Validate dependencies exist (check both legacy Deps and new DepSpecs)
	for _, t := range tasks {
		// Check legacy Deps
		for _, dep := range t.Deps {
			if _, ok := r.tasks[dep]; !ok {
				r.mu.Unlock()
				fmt.Fprintf(os.Stderr, "Error: task %q depends on unknown task %q\n", t.Name, dep)
				os.Exit(1)
			}
		}
		// Check DepSpecs (including parallel groups)
		for _, spec := range t.DepSpecs {
			for _, dep := range spec.Tasks {
				if _, ok := r.tasks[dep]; !ok {
					r.mu.Unlock()
					fmt.Fprintf(os.Stderr, "Error: task %q depends on unknown task %q\n", t.Name, dep)
					os.Exit(1)
				}
			}
		}
	}
	r.mu.Unlock()

	// Define flags using a new FlagSet to avoid conflicts if Main() is called multiple times
	fs := flag.NewFlagSet(os.Args[0], flag.ExitOnError)
	var (
		reset    bool
		from     string
		dryRun   bool
		verbose  bool
		progress bool
		help     bool
	)

	fs.BoolVar(&reset, "reset", false, "Clear checkpoints before running")
	fs.StringVar(&from, "from", "", "Skip tasks before this one")
	fs.BoolVar(&dryRun, "dry-run", false, "Show what would run without executing")
	fs.BoolVar(&verbose, "v", false, "Verbose output")
	fs.BoolVar(&verbose, "verbose", false, "Verbose output")
	fs.BoolVar(&progress, "progress", false, "Show progress bar during execution")
	fs.BoolVar(&help, "h", false, "Show help")
	fs.BoolVar(&help, "help", false, "Show help")

	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: %s [flags] <task>\n\n", os.Args[0])
		fmt.Fprintf(os.Stderr, "Flags:\n")
		fs.PrintDefaults()
		fmt.Fprintf(os.Stderr, "\nTasks:\n")
		r.printTasks()
	}

	_ = fs.Parse(os.Args[1:]) // error handled by flag.ExitOnError

	r.SetVerbose(verbose)

	// Handle help
	if help {
		fs.Usage()
		os.Exit(0)
	}

	// Handle reset
	if reset {
		if err := r.Reset(); err != nil {
			fmt.Fprintf(os.Stderr, "Error resetting checkpoints: %v\n", err)
			os.Exit(1)
		}
		if verbose {
			fmt.Println("Checkpoints cleared")
		}
	}

	// Get task name
	args := fs.Args()
	if len(args) == 0 {
		// List tasks
		fmt.Println("Tasks:")
		r.printTasks()
		os.Exit(0)
	}

	taskName := args[0]

	// Validate task exists
	r.mu.RLock()
	_, taskExists := r.tasks[taskName]
	r.mu.RUnlock()
	if !taskExists {
		fmt.Fprintf(os.Stderr, "Unknown task: %s\n\n", taskName)
		fmt.Fprintf(os.Stderr, "Available tasks:\n")
		r.printTasks()
		os.Exit(1)
	}

	// Handle dry-run
	if dryRun {
		if err := r.DryRun(taskName); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		os.Exit(0)
	}

	// Set up progress bar if requested
	if progress {
		r.OnProgress(func(p Progress) {
			printProgressBar(p)
		})
	}

	// Execute task
	var err error
	if from != "" {
		err = r.ExecuteFrom(taskName, from)
	} else {
		err = r.Execute(taskName)
	}

	// Clear progress bar line if it was shown
	if progress {
		fmt.Print("\r\033[K") // Clear the line
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

// printProgressBar displays a simple progress bar
func printProgressBar(p Progress) {
	if p.Total == 0 {
		return
	}

	const barWidth = 30
	percent := float64(p.Completed) / float64(p.Total)
	filled := int(percent * barWidth)

	bar := make([]byte, barWidth)
	for i := 0; i < barWidth; i++ {
		if i < filled {
			bar[i] = '='
		} else if i == filled {
			bar[i] = '>'
		} else {
			bar[i] = ' '
		}
	}

	status := ""
	if p.Current != "" {
		status = fmt.Sprintf(" [%s]", p.Current)
		// Truncate status if too long
		if len(status) > 40 {
			status = status[:37] + "...]"
		}
	}

	// Use carriage return to overwrite the line
	fmt.Printf("\r[%s] %d/%d (%.0f%%)%s\033[K",
		string(bar), p.Completed, p.Total, percent*100, status)
}

// printTasks outputs all tasks in a formatted list
func (r *Reprise) printTasks() {
	r.mu.RLock()
	defer r.mu.RUnlock()

	// Sort tasks by name
	names := make([]string, 0, len(r.tasks))
	for name := range r.tasks {
		names = append(names, name)
	}
	sort.Strings(names)

	// Find max name length for alignment
	maxLen := 0
	for _, name := range names {
		if len(name) > maxLen {
			maxLen = len(name)
		}
	}

	// Print tasks
	for _, name := range names {
		task := r.tasks[name]
		fmt.Printf("  %-*s  %s\n", maxLen, name, task.Description)
	}
}

// Main is the package-level CLI entry point
func Main(tasks ...*TaskDef) {
	getDefault().Main(tasks...)
}
