terraform {
  encryption {
    key_provider "pbkdf2" "main" {
      passphrase = "tfstate-lookup-test-passphrase"
    }
    method "aes_gcm" "main" {
      keys = key_provider.pbkdf2.main
    }
    state {
      method = method.aes_gcm.main
    }
  }
}

resource "terraform_data" "foo" {
  input = "bar"
}

output "foo" {
  value = terraform_data.foo.output
}
