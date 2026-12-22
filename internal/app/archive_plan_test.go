package app

import (
	"strings"
	"testing"
)

func TestArchivePlanWarningsDetectsSelfInclusionAndOverlap(t *testing.T) {
	warnings, err := archivePlanWarnings([]string{"/tmp/a.txt", "/tmp/dir"}, "/tmp/dir/out.zip")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(warnings) == 0 || !strings.Contains(strings.Join(warnings, "\n"), "self-inclusion") {
		t.Fatalf("output inside source should warn: %v", warnings)
	}

	warnings, err = archivePlanWarnings([]string{"/tmp/dir", "/tmp/dir/sub"}, "/tmp/out.zip")
	if err != nil {
		t.Fatalf("unexpected overlap error: %v", err)
	}
	if len(warnings) == 0 || !strings.Contains(strings.Join(warnings, "\n"), "overlapping source") {
		t.Fatalf("overlapping sources should warn: %v", warnings)
	}

	warnings, err = archivePlanWarnings([]string{"/tmp/a.txt", "/tmp/./a.txt/"}, "/tmp/out.zip")
	if err != nil {
		t.Fatalf("unexpected duplicate error: %v", err)
	}
	if len(warnings) == 0 || !strings.Contains(strings.Join(warnings, "\n"), "duplicate") {
		t.Fatalf("duplicate source should warn: %v", warnings)
	}
}

func TestArchivePlanWarningsRejectsOutputSameAsSource(t *testing.T) {
	_, err := archivePlanWarnings([]string{"/tmp/a.txt", "/tmp/dir"}, "/tmp/./dir/../a.txt")
	if err == nil || !strings.Contains(err.Error(), "must not equal") {
		t.Fatalf("expected output==source error, got %v", err)
	}
	// Windows drive paths are compared case-insensitively.
	_, err = archivePlanWarnings([]string{`C:\Data\a.txt`}, `c:/data/A.TXT`)
	if err == nil || !strings.Contains(err.Error(), "must not equal") {
		t.Fatalf("expected Windows output==source error, got %v", err)
	}
}

func TestArchivePlanWarningsCleanPlanIsQuiet(t *testing.T) {
	warnings, err := archivePlanWarnings([]string{"/tmp/a.txt", "/tmp/b.txt"}, "/tmp/out.zip")
	if err != nil || len(warnings) != 0 {
		t.Fatalf("clean plans should not warn: warnings=%v err=%v", warnings, err)
	}
}

func TestArchivePlanWarningsWindowsDriveRootAndUNC(t *testing.T) {
	warnings, err := archivePlanWarnings([]string{`C:\..`}, `c:/out.zip`)
	if err != nil {
		t.Fatalf("unexpected error for Windows drive root: %v", err)
	}
	if len(warnings) == 0 || !strings.Contains(strings.Join(warnings, "\n"), "self-inclusion") {
		t.Fatalf("expected self-inclusion warning for C:\\.. -> c:/out.zip, got %v", warnings)
	}

	warnings, err = archivePlanWarnings([]string{`\\Server\Share\Dir`}, `//server/share/dir/out.zip`)
	if err != nil {
		t.Fatalf("unexpected error for UNC self-inclusion: %v", err)
	}
	if len(warnings) == 0 || !strings.Contains(strings.Join(warnings, "\n"), "self-inclusion") {
		t.Fatalf("expected UNC self-inclusion warning, got %v", warnings)
	}

	_, err = archivePlanWarnings([]string{`\\Server\Share\a.zip`}, `//server/share/sub/../A.ZIP`)
	if err == nil || !strings.Contains(err.Error(), "must not equal") {
		t.Fatalf("expected UNC output==source error, got %v", err)
	}
}
