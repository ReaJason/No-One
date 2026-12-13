package mcpserver_test

import (
	"os"
	"testing"

	"noone/internal/testenv"
)

func TestMain(m *testing.M) {
	os.Exit(testenv.RunMain(m))
}
