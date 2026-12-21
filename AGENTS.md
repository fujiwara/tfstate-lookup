# AGENTS.md

This file provides guidance to AI coding agents when working with code in this repository.

## Build and Test Commands

```bash
# Run all tests
go test ./...

# Run tests for a specific package
go test ./tfstate

# Run a specific test
go test -run TestLookup ./tfstate

# Install the CLI
go install github.com/fujiwara/tfstate-lookup/cmd/tfstate-lookup

# Run the KMS tests of OpenTofu state encryption against emulators (skipped when unset; CI sets them)
#   aws-emulator: https://github.com/aws/aws-emulator, floci-gcp: https://github.com/floci-io/floci-gcp
TFSTATE_LOOKUP_TEST_AWS_KMS_ENDPOINT=https://127.0.0.1:9297 \
TFSTATE_LOOKUP_TEST_AWS_KMS_CA_BUNDLE=$HOME/.aws/emulator/9297/ca.pem \
TFSTATE_LOOKUP_TEST_GCP_KMS_ENDPOINT=127.0.0.1:4588 \
  go test ./opentofu

# Format code (required before commit)
go fmt ./...

# Build with selective backends (exclude unused backends)
go build -tags no_gcs,no_azurerm,no_tfe ./...
```

## Architecture Overview

tfstate-lookup is a Go tool and library for looking up Terraform state file resources. It supports both CLI usage and programmatic usage as a Go package.

### Package Structure

```
cmd/tfstate-lookup/main.go  # CLI entry point
opentofu/
├── encryption.go           # Decrypts states encrypted by OpenTofu (config, aes_gcm, pbkdf2)
├── aws_kms.go              # aws_kms key provider (build tag: !no_s3)
├── aws_kms_stub.go         # aws_kms stub when excluded (build tag: no_s3)
├── gcp_kms.go              # gcp_kms key provider (build tag: !no_gcs)
└── gcp_kms_stub.go         # gcp_kms stub when excluded (build tag: no_gcs)
tfstate/
├── lookup.go               # Main TFState, Object types and Read/ReadURL functions
├── funcs.go                # Template FuncMap for tfstate lookups
├── jsonnet.go              # Jsonnet native functions
├── remote.go               # Remote backend dispatch, fetch (read the whole body with retries)
├── remote_http.go          # HTTP backend (always available)
├── remote_s3.go            # S3 backend (build tag: !no_s3)
├── remote_s3_stub.go       # S3 stub when excluded (build tag: no_s3)
├── remote_gcs.go           # GCS backend (build tag: !no_gcs)
├── remote_gcs_stub.go      # GCS stub when excluded (build tag: no_gcs)
├── remote_azurerm.go       # Azure backend (build tag: !no_azurerm)
├── remote_azurerm_stub.go  # Azure stub when excluded (build tag: no_azurerm)
├── remote_tfe.go           # TFE backend (build tag: !no_tfe)
└── remote_tfe_stub.go      # TFE stub when excluded (build tag: no_tfe)
```

### Core Components

- **TFState**: Main struct with `Lookup()`, `List()`, `Dump()` methods
- **Object**: Wrapper for lookup results with JSON serialization and gojq query support
- **ReadURL()**: Entry point supporting multiple URL schemes
- **opentofu.DecryptState()**: Decrypts a state encrypted by OpenTofu. Called from `parse` in `tfstate/lookup.go`. The `opentofu` package is an independent implementation, must not import the OpenTofu code base or the `tfstate` package, and everything specific to OpenTofu state encryption belongs there

### Selective Backend Build (Build Tags)

For smaller binaries, use build tags to exclude unused backends:

```bash
# Exclude GCS, AzureRM, and TFE backends (keep only S3)
go build -tags no_gcs,no_azurerm,no_tfe ./...

# Exclude all cloud backends
go build -tags no_s3,no_gcs,no_azurerm,no_tfe ./...
```

Available build tags:
- `no_s3` - Exclude AWS S3 backend and the OpenTofu `aws_kms` key provider
- `no_gcs` - Exclude Google Cloud Storage backend and the OpenTofu `gcp_kms` key provider
- `no_azurerm` - Exclude Azure Blob Storage backend
- `no_tfe` - Exclude Terraform Cloud/Enterprise backend

### Supported URL Schemes

- `file://path` or plain path: Local file
- `http://` / `https://`: HTTP fetch (always available, stdlib only)
- `s3://bucket/key`: AWS S3
- `gs://bucket/key`: Google Cloud Storage
- `azurerm://resource-group/storage-account/container/blob`: Azure Blob Storage
- `remote://host/org/workspace`: Terraform Cloud/Enterprise

### Key Environment Variables

- `TF_WORKSPACE`: Terraform workspace name
- `TFE_TOKEN`: Terraform Cloud/Enterprise API token
- `AWS_ENDPOINT_URL_S3`: Custom S3 endpoint for S3-compatible storage
- `GOOGLE_ENCRYPTION_KEY`: GCS customer-supplied encryption key
- `TFSTATE_LOOKUP_OPENTOFU_ENCRYPTION`: JSON config of key providers to decrypt OpenTofu encrypted states
