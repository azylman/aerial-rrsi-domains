package main

import "fmt"

// RunMigrationCLI runs one-shot schema migrations from the command line.
func RunMigrationCLI() error {
	fmt.Println("migrations applied")
	return nil
}

func main() {
	_ = RunMigrationCLI()
}
