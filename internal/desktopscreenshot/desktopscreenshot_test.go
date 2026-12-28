package desktopscreenshot

import (
	"errors"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

func TestParseAllowedRoots(t *testing.T) {
	got := ParseAllowedRoots(" /srv/evidence \n\n\t/srv/桌面\n /srv/evidence ")
	want := []string{"/srv/evidence", "/srv/桌面", "/srv/evidence"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseAllowedRoots() = %#v, want %#v", got, want)
	}
}

func TestValidateCaptureAllowedRoots(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX path containment assertions are covered on unix hosts")
	}
	root := t.TempDir()
	outside := t.TempDir()

	cases := []struct {
		name       string
		action     string
		outputPath string
		roots      []string
		wantReason string
	}{
		{
			name:       "probe ignores roots",
			action:     "probe",
			outputPath: "",
			roots:      []string{root},
		},
		{
			name:       "no roots ignores output path",
			action:     "capture",
			outputPath: filepath.Join(outside, "shot.png"),
		},
		{
			name:       "capture requires output path",
			action:     "capture",
			outputPath: " ",
			roots:      []string{root},
			wantReason: ReasonPathRequiredForAllowedRoots,
		},
		{
			name:       "capture accepts path inside root",
			action:     "CAPTURE",
			outputPath: filepath.Join(root, "nested", "shot.png"),
			roots:      []string{root},
		},
		{
			name:       "capture rejects sibling prefix",
			action:     "capture",
			outputPath: root + "-sibling/shot.png",
			roots:      []string{root},
			wantReason: ReasonPathOutsideAllowedRoots,
		},
		{
			name:       "capture rejects traversal",
			action:     "capture",
			outputPath: filepath.Join(root, "..", filepath.Base(outside), "shot.png"),
			roots:      []string{root},
			wantReason: ReasonPathOutsideAllowedRoots,
		},
		{
			name:       "capture rejects relative path",
			action:     "capture",
			outputPath: "shot.png",
			roots:      []string{root},
			wantReason: ReasonPathOutsideAllowedRoots,
		},
		{
			name:       "capture rejects path outside root",
			action:     "capture",
			outputPath: filepath.Join(outside, "shot.png"),
			roots:      []string{root},
			wantReason: ReasonPathOutsideAllowedRoots,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateCaptureAllowedRoots(tc.action, tc.outputPath, tc.roots)
			if tc.wantReason == "" {
				if err != nil {
					t.Fatalf("ValidateCaptureAllowedRoots() error = %v", err)
				}
				return
			}
			target, ok := errors.AsType[*Error](err)
			if !ok {
				t.Fatalf("ValidateCaptureAllowedRoots() error = %T %v, want *Error", err, err)
			}
			if target.Code != CodePermissionDenied || target.ReasonCode != tc.wantReason {
				t.Fatalf("error = %+v, want permission_denied/%s", target, tc.wantReason)
			}
		})
	}
}
