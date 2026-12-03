package main

import (
	"testing"

	"mailrail/internal/tui/renderviewer"
)

func TestRunPlanCombinesMeasurementWithTheRequestedSnapshot(t *testing.T) {
	for _, testCase := range []struct {
		name                                  string
		measureSet, snapshot                  bool
		wantMeasure, wantSnapshotAfterMeasure bool
	}{
		{"ni medir ni snapshot", false, false, false, false},
		{"solo snapshot", false, true, false, false},
		{"solo medir", true, false, true, false},
		{"las dos: medir y además escribir el frame", true, true, true, true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			measure, snapshotAfter := runPlan(testCase.measureSet, testCase.snapshot)
			if measure != testCase.wantMeasure || snapshotAfter != testCase.wantSnapshotAfterMeasure {
				t.Fatalf("runPlan(%v, %v) = (%v, %v)", testCase.measureSet, testCase.snapshot, measure, snapshotAfter)
			}
		})
	}
}

func TestCheckOptionConflictRejectsOptionsThatWouldBeIgnored(t *testing.T) {
	if err := checkOptionConflict(renderviewer.ModeVisual, renderviewer.ImageSourceBytes); err == nil {
		t.Fatal("the visual mode cannot honour per-image bytes and must say so")
	}
	for _, combination := range []struct {
		mode   renderviewer.RepresentationMode
		source renderviewer.ImageSource
	}{
		{renderviewer.ModeVisual, renderviewer.ImageSourceViewport},
		{renderviewer.ModeVisual, renderviewer.ImageSourceAuto},
		{renderviewer.ModeHybrid, renderviewer.ImageSourceBytes},
		{renderviewer.ModeHybrid, renderviewer.ImageSourceViewport},
	} {
		if err := checkOptionConflict(combination.mode, combination.source); err != nil {
			t.Fatalf("combination %+v rejected: %v", combination, err)
		}
	}
}
