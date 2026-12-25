package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/shoonya0/tomatolive/internal/config"
	"github.com/stretchr/testify/require"
)

func TestLoadDotEnvFindsParentAndKeepsRealEnv(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "cmd", "server")
	require.NoError(t, os.MkdirAll(sub, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".env"), []byte(
		"# comment\n\nDOTENV_A=one\nexport DOTENV_B=\"two words\"\nDOTENV_C='x'\nDOTENV_KEEP=fromfile\nnot a pair\n"), 0o600))
	t.Chdir(sub)
	t.Setenv("DOTENV_KEEP", "fromenv")
	for _, k := range []string{"DOTENV_A", "DOTENV_B", "DOTENV_C"} {
		os.Unsetenv(k)
		t.Cleanup(func() { os.Unsetenv(k) })
	}

	path, err := config.LoadDotEnv()
	require.NoError(t, err)
	require.Equal(t, filepath.Join(root, ".env"), path)
	require.Equal(t, "one", os.Getenv("DOTENV_A"))
	require.Equal(t, "two words", os.Getenv("DOTENV_B"))
	require.Equal(t, "x", os.Getenv("DOTENV_C"))
	require.Equal(t, "fromenv", os.Getenv("DOTENV_KEEP"), "a real environment variable wins")
}

func TestLoadDotEnvMissingFileIsFine(t *testing.T) {
	t.Chdir(t.TempDir())
	path, err := config.LoadDotEnv()
	require.NoError(t, err)
	require.Empty(t, path)
}
