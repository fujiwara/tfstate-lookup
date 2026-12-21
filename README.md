# tfstate-lookup

Lookup resource attributes in tfstate.

## Install

### homebrew

```
$ brew install fujiwara/tap/tfstate-lookup
```

### [Binary releases](https://github.com/fujiwara/tfstate-lookup/releases)

## Usage (command)

```
Usage of tfstate-lookup:
  -dump
        dump all resources
  -i    interactive mode
  -j    run jid after selecting an item
  -opentofu-encryption string
        OpenTofu state encryption config (JSON). default: $TFSTATE_LOOKUP_OPENTOFU_ENCRYPTION
  -s string
        tfstate file path or URL (default "terraform.tfstate")
  -s3-endpoint-url string
        S3 endpoint URL
  -state string
        tfstate file path or URL (default "terraform.tfstate")
  -timeout duration
        timeout for reading tfstate
```

Supported URL schemes are http(s), s3, gs, azurerm, file or remote (for Terraform Cloud and Terraform Enterprise).

```console
$ tfstate-lookup -s .terraform/terraform.tfstate aws_vpc.main.id
vpc-1a2b3c4d

$ tfstate-lookup aws_vpc.main
{
  "arn": "arn:aws:ec2:ap-northeast-1:123456789012:vpc/vpc-1a2b3c4d",
  "assign_generated_ipv6_cidr_block": false,
  "cidr_block": "10.0.0.0/16",
  "default_network_acl_id": "acl-001234567890abcde",
  "default_route_table_id": "rtb-001234567890abcde",
  "default_security_group_id": "sg-01234567890abcdef",
  "dhcp_options_id": "dopt-64569903",
  "enable_classiclink": false,
  "enable_classiclink_dns_support": false,
  "enable_dns_hostnames": true,
  "enable_dns_support": true,
  "id": "vpc-1a2b3c4d",
  "instance_tenancy": "default",
  "ipv6_association_id": "",
  "ipv6_cidr_block": "",
  "main_route_table_id": "rtb-001234567890abcde",
  "owner_id": "123456789012",
  "tags": {
    "Name": "main"
  }
}
```

A remote state is supported only S3, GCS, AzureRM and Terraform Cloud / Terraform Enterprise backend currently.

### Parent key access for indexed resources

You can access parent keys of resources defined with `count` or `for_each` to get all instances at once.

#### Count resources (array)

```console
$ tfstate-lookup aws_instance.web
[
  {
    "id": "i-1234567890abcdef0",
    "instance_type": "t3.micro",
    ...
  },
  {
    "id": "i-0987654321fedcba0", 
    "instance_type": "t3.micro",
    ...
  }
]

$ tfstate-lookup aws_instance.web[0].id
i-1234567890abcdef0
```

#### For_each resources (map)

```console
$ tfstate-lookup aws_s3_bucket.example
{
  "staging": {
    "id": "my-bucket-staging",
    "bucket": "my-bucket-staging",
    ...
  },
  "production": {
    "id": "my-bucket-production",
    "bucket": "my-bucket-production", 
    ...
  }
}

$ tfstate-lookup 'aws_s3_bucket.example["staging"].id'
my-bucket-staging
```

### Interactive mode

You can use interactive mode with `-i` option.

```console
$ tfstate-lookup -i
Search: █
? Select an item: 
  ▸ aws_acm_certificate.foo
    aws_acm_certificate_validation.foo
    aws_cloudwatch_log_group.foo
    aws_ecs_cluster.foo
...
```

When you select an item, it shows the attributes of the resource.

### Run jid after selecting an item

You can run [jid](https://github.com/simeji/jid) after selecting an item with `-j` option.

jid is a JSON incremental digger.

`tfstate-lookup -i -j` runs jid after selecting an item.

`tfstate-lookup -j some.resource` runs jid for the attributes of the resource.

tfstate-lookup integrates jid as a library, so you don't need to install jid command.

See also [simiji/jid](https://github.com/simeji/jid).

### Dump all resources, outputs, and data sources in tfstate

You can dump all resources, outputs, and data sources in tfstate with `-dump` option.

```console
$ tfstate-lookup -dump
```

The output is a JSON object. The keys are the address of the resource, output, or data source. The values are the same as the lookup result.

```jsonnet
{
  "aws_vpc.main": {
    "arn": "arn:aws:ec2:ap-northeast-1:123456789012:vpc/vpc-1a2b3c4d",
    "assign_generated_ipv6_cidr_block": false,
    // ...
  },
  "data.aws_ami.foo": {
    "arn": "arn:aws:ec2:ap-northeast-1:123456789012:ami/ami-1a2b3c4d",
    // ...
  },
  "output.foo": "bar",
  // ...
}
```

## Usage (Go package)

See details in [godoc](https://pkg.go.dev/github.com/fujiwara/tfstate-lookup/tfstate).

```go
package main

import(
    "fmt"
    "os"

    "github.com/fujiwara/tfstate-lookup/tfstate"
)

func main() {
    state, _ := tfstate.ReadURL(ctx, "s3://mybucket/terraform.tfstate")
    attrs, _ := state.Lookup("aws_vpc.main.id")
    fmt.Println(attrs.String())
}
```


### Selective backend build

When using tfstate-lookup as a library, you can reduce the binary size by excluding unused backends with build tags.

Available build tags:
- `no_s3` - Exclude AWS S3 backend (and the `aws_kms` key provider for OpenTofu state encryption)
- `no_gcs` - Exclude Google Cloud Storage backend (and the `gcp_kms` key provider for OpenTofu state encryption)
- `no_azurerm` - Exclude Azure Blob Storage backend
- `no_tfe` - Exclude Terraform Cloud/Enterprise backend

```console
$ go build -tags no_gcs,no_azurerm,no_tfe ./...
```

Binary size comparison (example):
| Build | Size |
|-------|------|
| All backends | 61MB |
| S3 only (`-tags no_gcs,no_azurerm,no_tfe`) | 26MB |
| No cloud backends (`-tags no_s3,no_gcs,no_azurerm,no_tfe`) | 15MB |

## Supported tfstate URL format

- Local file `file://path/to/terraform.tfstate`
- HTTP/HTTPS `https://example.com/terraform.tfstate`
- Amazon S3 `s3://{bucket}/{key}`
- Terraform Cloud `remote://app.terraform.io/{organization}/{workspaces}`
  - `TFE_TOKEN` environment variable is required.
  - The API path is resolved via service discovery (`/.well-known/terraform.json`, `tfe.v2`), so Terraform-compatible servers such as Terrakube (`/remote/tfe/v2/`) work. Falls back to `/api/v2/` if discovery fails.
  - A discovered endpoint that would downgrade `https` to `http` is rejected.
- Google Cloud Storage `gs://{bucket}/{key}`
- Azure Blog Storage
  - `azurerm://{resource_group_name}/{storage_account_name}/{container_name}/{blob_name}`
  - `azurerm://{subscription_id}@{resource_group_name}/{storage_account_name}/{container_name}/{blob_name}`

When reading the body of a remote tfstate fails (e.g. the connection is reset), tfstate-lookup fetches it again, up to 3 times in total. This also applies to a remote backend referenced by a local tfstate.

### S3 endpoint URL support

You can specify the S3 endpoint URL with `-s3-endpoint-url` option. `AWS_ENDPOINT_URL_S3` environment variable is also supported.

```console
$ tfstate-lookup -s3-endpoint-url http://localhost:9000 s3://mybucket/terraform.tfstate

$ AWS_ENDPOINT_URL_S3=http://localhost:9000 tfstate-lookup s3://mybucket/terraform.tfstate
```

This option is useful for S3 compatible storage services.

### Google Cloud Storage authentication

tfstate-lookup uses [Application Default Credentials (ADC)](https://cloud.google.com/docs/authentication/application-default-credentials) for GCS authentication.

```console
$ gcloud auth application-default login
$ tfstate-lookup -s gs://your-bucket/terraform.tfstate
```

> **Note**: `gcloud auth login` is not sufficient. You must use `gcloud auth application-default login` for Go client libraries.

See [examples/gcs](examples/gcs) for more details.

### Azure Blob Storage authentication

tfstate-lookup uses [DefaultAzureCredential](https://pkg.go.dev/github.com/Azure/azure-sdk-for-go/sdk/azidentity#DefaultAzureCredential) for Azure authentication.

```console
$ az login --scope https://management.core.windows.net//.default
$ export ARM_USE_AZUREAD=true
$ tfstate-lookup -s azurerm://resource-group/storage-account/container/terraform.tfstate
```

> **Note**: If MFA is enabled, you must use `az login --scope https://management.core.windows.net//.default`.

See [examples/azure](examples/azure) for more details.

### Terraform Workspace support

You can specify the Terraform workspace with `TF_WORKSPACE` environment variable.

## OpenTofu state encryption

tfstate-lookup can read a state encrypted by [OpenTofu's state encryption](https://opentofu.org/docs/language/state/encryption/). An encrypted state is detected and decrypted automatically, wherever it is read from.

This is an independent implementation of the decryption. It does not read the `encryption` block or `TF_ENCRYPTION` of OpenTofu, so the key providers have to be configured for tfstate-lookup as JSON.

Supported:

- Method: `aes_gcm` (without `aad`)
- Key providers: `pbkdf2`, `aws_kms`, `gcp_kms`

Not supported: chained key providers, `aad` of `aes_gcm`, and the `openbao`, `azure_vault` and `external` key providers / methods.

### Configuration

Set the JSON to the `TFSTATE_LOOKUP_OPENTOFU_ENCRYPTION` environment variable, or pass it to the `-opentofu-encryption` flag.

```json
{
  "key_providers": {
    "key_provider.pbkdf2.main": {
      "passphrase_env": "TF_VAR_passphrase"
    },
    "key_provider.aws_kms.main": {
      "kms_key_id": "alias/tfstate",
      "region": "ap-northeast-1"
    },
    "key_provider.gcp_kms.main": {
      "kms_encryption_key": "projects/my-project/locations/global/keyRings/my-ring/cryptoKeys/my-key"
    }
  }
}
```

The keys of `key_providers` are the names of the key providers in the OpenTofu configuration, `key_provider.<type>.<name>`. If the key provider sets `encrypted_metadata_alias`, use the alias as the key and add `"type"` (`pbkdf2`, `aws_kms` or `gcp_kms`).

| Key provider | Field | |
|---|---|---|
| `pbkdf2` | `passphrase_env` | Required. The name of the environment variable that holds the passphrase. The passphrase itself cannot be written in the JSON. |
| `aws_kms` | `kms_key_id` | Optional for symmetric keys. |
| `aws_kms` | `region` | Optional. Defaults to the region of `kms_key_id` if it is an ARN, or the region of the AWS SDK configuration. |
| `gcp_kms` | `kms_encryption_key` | Required. |
| `gcp_kms` | `additional_authenticated_data` | Required if it is set in the OpenTofu configuration. The same base64 value. |

A state encrypted with `aws_kms` can be decrypted without any configuration if the KMS key is symmetric and the region is configured for the AWS SDK (e.g. `AWS_REGION`).

```console
$ export TFSTATE_LOOKUP_OPENTOFU_ENCRYPTION='{"key_providers":{"key_provider.pbkdf2.main":{"passphrase_env":"TF_VAR_passphrase"}}}'
$ tfstate-lookup -s s3://mybucket/terraform.tfstate aws_vpc.main.id
```

### Go package

Without any option, `tfstate.Read`, `tfstate.ReadFile` and `tfstate.ReadURL` use `TFSTATE_LOOKUP_OPENTOFU_ENCRYPTION`. To configure it in the code, pass `tfstate.WithOpenTofuEncryption`. `PassphraseFunc` lets you get the passphrase from anywhere, such as a secret manager.

```go
state, err := tfstate.ReadURL(ctx, "s3://mybucket/terraform.tfstate",
    tfstate.WithOpenTofuEncryption(opentofu.EncryptionConfig{
        PassphraseFunc: func(ctx context.Context, keyProvider string) (string, error) {
            return getPassphrase(ctx, keyProvider)
        },
    }),
)
```

The KMS endpoints can be changed, e.g. to test your code with an emulator.

- `aws_kms`: Set the `AWS_ENDPOINT_URL_KMS` environment variable, as the AWS SDK supports.
- `gcp_kms`: Set the options of the Cloud KMS client by `SetGCPKMSClientOptions`.

```go
cfg := opentofu.EncryptionConfig{
    KeyProviders: map[string]opentofu.KeyProviderConfig{
        "key_provider.gcp_kms.main": {KMSEncryptionKey: keyName},
    },
}
cfg.SetGCPKMSClientOptions(
    option.WithEndpoint("localhost:4588"),
    option.WithoutAuthentication(),
    option.WithGRPCDialOption(grpc.WithTransportCredentials(insecure.NewCredentials())),
)
state, err := tfstate.ReadURL(ctx, loc, tfstate.WithOpenTofuEncryption(cfg))
```

The [opentofu](opentofu) package can also be used alone to decrypt a state: `opentofu.DecryptState(ctx, encrypted, cfg)`.

## LICENSE

[Mozilla Public License Version 2.0](LICENSE)
