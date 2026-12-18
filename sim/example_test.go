//go:build !js || !wasm

package sim_test

import (
	"fmt"
	"math/rand/v2"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/replay"
	"github.com/monstercameron/GoWebFrameWerks/sim"
)

type counterModel struct {
	failAtThree bool
	count       int
}

func (m *counterModel) Reset(_ uint64) {
	m.count = 0
}

func (m *counterModel) GenerateStep(rng *rand.Rand, idx int) sim.Step {
	if rng.IntN(4) == 0 {
		return sim.Step{
			Index:     idx,
			Kind:      sim.StepTick,
			AdvanceMs: 50,
		}
	}
	if rng.IntN(3) == 0 && !m.failAtThree {
		return sim.Step{
			Index: idx,
			Kind:  sim.StepAction,
			Name:  "role:button:Decrement",
		}
	}
	return sim.Step{
		Index: idx,
		Kind:  sim.StepAction,
		Name:  "role:button:Increment",
	}
}

func (m *counterModel) Apply(step sim.Step) error {
	if step.Kind != sim.StepAction {
		return nil
	}
	switch step.Name {
	case "role:button:Increment":
		m.count++
	case "role:button:Decrement":
		if m.count > 0 {
			m.count--
		}
	}
	return nil
}

func (m *counterModel) CheckInvariants() []sim.InvariantViolation {
	if m.count < 0 {
		return []sim.InvariantViolation{{
			Name:   "non_negative",
			Detail: "count dropped below zero",
		}}
	}
	if m.failAtThree && m.count >= 3 {
		return []sim.InvariantViolation{{
			Name:   "max_count",
			Detail: "count reached 3",
		}}
	}
	return nil
}

func ExampleRun() {
	report := sim.Run(&counterModel{}, sim.Config{
		Seeds:        4,
		BaseSeed:     1,
		StepsPerSeed: 12,
	})

	fmt.Println(report.Passed(), report.SeedsRun, report.TotalSteps)
	// Output:
	// true 4 48
}

func ExampleNewHarness() {
	harness := sim.NewHarness(&counterModel{}, sim.Config{
		Seeds:        2,
		BaseSeed:     10,
		StepsPerSeed: 5,
	})

	steps, violation := harness.TraceSeed(10)
	report := harness.Run()

	fmt.Println(len(steps), violation == nil, report.Passed())
	// Output:
	// 5 true true
}

func ExampleExportReplay() {
	report := sim.Run(&counterModel{failAtThree: true}, sim.Config{
		Seeds:              1,
		BaseSeed:           1,
		StepsPerSeed:       20,
		StopOnFirstFailure: true,
	})

	f := report.Failures[0]
	raw := sim.ExportReplay(f, "/counter")
	sess, err := replay.DecodeJSON(raw)
	if err != nil {
		panic(err)
	}
	summary := sim.FormatFailure(f)

	fmt.Println(report.Passed(), len(f.MinimalSteps), sess.InitialURL, len(sess.Steps), strings.Contains(summary, "invariant: max_count"))
	// Output:
	// false 3 /counter 3 true
}
