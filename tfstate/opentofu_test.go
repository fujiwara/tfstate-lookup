package tfstate_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fujiwara/tfstate-lookup/opentofu"
	"github.com/fujiwara/tfstate-lookup/tfstate"
)

const (
	openTofuEncryptedState = "../opentofu/testdata/pbkdf2.tfstate"
	openTofuPassphrase     = "tfstate-lookup-test-passphrase"
	openTofuPassphraseEnv  = "TFSTATE_LOOKUP_TEST_PASSPHRASE"
	openTofuConfigJSON     = `{"key_providers":{"key_provider.pbkdf2.main":{"passphrase_env":"` + openTofuPassphraseEnv + `"}}}`
)

func assertOpenTofuState(t *testing.T, state *tfstate.TFState, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{
		"output.foo":            "bar",
		"terraform_data.foo.id": "86f1e618-e8fd-67c1-58e9-6d61a8a71649",
	} {
		obj, err := state.Lookup(key)
		if err != nil {
			t.Fatal(err)
		}
		if got := obj.String(); got != want {
			t.Errorf("%s = %s, want %s", key, got, want)
		}
	}
}

func TestReadOpenTofuEncryptedState(t *testing.T) {
	ctx := context.Background()
	abs, err := filepath.Abs(openTofuEncryptedState)
	if err != nil {
		t.Fatal(err)
	}
	locs := []string{openTofuEncryptedState, "file://" + abs}
	passphraseFunc := tfstate.WithOpenTofuEncryption(opentofu.EncryptionConfig{
		PassphraseFunc: func(context.Context, string) (string, error) { return openTofuPassphrase, nil },
	})

	t.Run("config from env", func(t *testing.T) {
		t.Setenv(openTofuPassphraseEnv, openTofuPassphrase)
		t.Setenv(opentofu.EncryptionConfigEnvKey, openTofuConfigJSON)

		f, err := os.Open(openTofuEncryptedState)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		state, err := tfstate.Read(ctx, f)
		assertOpenTofuState(t, state, err)

		state, err = tfstate.ReadFile(ctx, openTofuEncryptedState)
		assertOpenTofuState(t, state, err)

		for _, loc := range locs {
			state, err = tfstate.ReadURL(ctx, loc)
			assertOpenTofuState(t, state, err)
		}
	})

	t.Run("option", func(t *testing.T) {
		t.Setenv(opentofu.EncryptionConfigEnvKey, "")

		f, err := os.Open(openTofuEncryptedState)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		state, err := tfstate.Read(ctx, f, passphraseFunc)
		assertOpenTofuState(t, state, err)

		state, err = tfstate.ReadFile(ctx, openTofuEncryptedState, passphraseFunc)
		assertOpenTofuState(t, state, err)

		for _, loc := range locs {
			state, err = tfstate.ReadURL(ctx, loc, passphraseFunc)
			assertOpenTofuState(t, state, err)
		}
	})

	t.Run("option takes precedence over env", func(t *testing.T) {
		t.Setenv(opentofu.EncryptionConfigEnvKey, `{"key_providers":{"key_provider.pbkdf2.main":{"passphrase_env":"TFSTATE_LOOKUP_TEST_UNSET"}}}`)
		state, err := tfstate.ReadFile(ctx, openTofuEncryptedState, passphraseFunc)
		assertOpenTofuState(t, state, err)
	})

	t.Run("no config", func(t *testing.T) {
		t.Setenv(opentofu.EncryptionConfigEnvKey, "")
		_, err := tfstate.ReadFile(ctx, openTofuEncryptedState)
		if err == nil || !strings.Contains(err.Error(), "key_provider.pbkdf2.main") || !strings.Contains(err.Error(), opentofu.EncryptionConfigEnvKey) {
			t.Errorf("err = %v, want it to mention the key provider and %s", err, opentofu.EncryptionConfigEnvKey)
		}
	})
}
