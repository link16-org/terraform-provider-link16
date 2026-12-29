# Link16 provider for Terraform and OpenTofu

Take resource names from Link16 Identify on Azure, AWS, Kubernetes or any other platform.

- `link16_name` reserves a name and releases it on destroy.
- `link16_name_check` checks a name that comes from elsewhere.

```terraform
resource "link16_name" "key_vault" {
  template_alias = "azure-key-vault"
  resource_id    = "azurerm_key_vault.main"

  parameters = {
    workload    = "payments"
    environment = "prd"
  }
}
```

Pass `link16_name.key_vault.name` to the resource that needs the name.

## Documentation

- [Provider reference](docs/index.md)
- [Get started](docs/guides/getting-started.md)
- [Share a Project between states](docs/guides/shared-projects.md)
- [Move from azurecaf](docs/guides/migrate-from-azurecaf.md)
- [Resolve errors](docs/guides/troubleshooting.md)
- Complete examples for [Azure](examples/azure/main.tf), [AWS](examples/aws/main.tf) and
  [Kubernetes](examples/kubernetes/main.tf)

## Requirements

Terraform 1.8 or OpenTofu 1.10, or later.

## Development

The provider tests and the mocked example tests need no credentials. Adjust `linux_amd64` to your
platform:

```shell
go test ./...
go build -o ~/.terraform.d/plugins/registry.terraform.io/link16-org/link16/0.0.1/linux_amd64/terraform-provider-link16_v0.0.1 .
terraform -chdir=examples/azure init
terraform -chdir=examples/azure test
```

Regenerate `docs` after changing the schema, a template or an example:

```shell
go run github.com/hashicorp/terraform-plugin-docs/cmd/tfplugindocs@v0.25.0 generate --provider-name link16
```

## License

[Apache-2.0](LICENSE)
