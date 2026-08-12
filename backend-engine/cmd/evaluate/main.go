// Command evaluate is the accuracy and performance harness for the recognition
// engine. It builds an index from a fixed corpus, generates degraded query clips
// (noise, codec artefacts, band-pass, reverb), runs them through the matcher and
// reports accuracy, timestamp error and latency.
//
// Kept separate from the engine binary because it is a development tool, and
// because it deliberately depends on test fixtures the shipped engine must not.
//
// See docs/PLAN.md, Phase 9.
package main

import "fmt"

func main() {
	fmt.Println("evaluate: not implemented yet — see docs/PLAN.md, Phase 9")
}
