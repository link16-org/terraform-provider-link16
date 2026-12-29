---
page_title: "Get started"
description: |-
  Reserve a first name on Azure, AWS and Kubernetes.
---

# Get started

## Connect

Create a key for a service account (`l16sk_`) or a personal token (`l16pat_`) and keep it out of your
configuration:

```shell
export L16_SERVER="https://link16.example.com"
export L16_API_KEY="<key>"
```

| Operation | Grant |
| --- | --- |
| Preview, reserve or check a name | USER on the template |
| Refresh or import a name | READ on the template |
| Release a name | WRITE on the template |
| Select a template by `resource_type` | Compliance READ |

For a personal token, both the token and its owner need the grant.

Set your Organization and Project in the [provider block](../index.md).

## Reserve a name

Pass the `name` of each `link16_name` to the resource that uses it. The provider's
[repository](https://github.com/link16-org/terraform-provider-link16) has complete, tested
configurations under `examples`.

### Azure Key Vault

Create a template from the Azure Key Vault blueprint. Use the result as `name` of the
`azurerm_key_vault`.

```terraform
resource "link16_name" "key_vault" {
  template_alias = "azure-key-vault"
  resource_id    = "azurerm_key_vault.main"

  parameters = {
    workload    = "payments"
    environment = "dev"
  }
}
```

This gives a name such as `kv-paymentsdev-7k2m9`. The Azure Storage Account blueprint takes the same
parameters under the alias `azure-storage-account`.

### AWS S3 bucket

Create a template with the alias `s3-bucket` from `workload`, `-`, `environment`, `-` and five random
characters. Use the result as `bucket` of the `aws_s3_bucket`.

```terraform
resource "link16_name" "bucket" {
  template_alias = "s3-bucket"
  resource_id    = "aws_s3_bucket.documents"

  parameters = {
    workload    = "payments"
    environment = "dev"
  }
}
```

This gives a name such as `payments-dev-7k2m9`. In the shared namespace, a general purpose bucket name must be
unique within its AWS partition, across all accounts.

For an IAM role, create a template with the alias `iam-role` from `role-`, `workload`, `-` and
`environment`. The same parameters then give `role-payments-dev`.

### Kubernetes Namespace

Create a template from the Kubernetes namespace blueprint under Generic. Use the result as
`metadata.name` of the `kubernetes_namespace_v1`.

```terraform
resource "link16_name" "namespace" {
  template_alias = "kubernetes-namespace"
  resource_id    = "kubernetes_namespace_v1.payments"

  parameters = {
    workload    = "payments"
    environment = "dev"
  }
}
```

This gives `payments-dev`. A Namespace name is unique within its cluster, so several clusters can use the
same one. For a separate reservation per cluster, add a parameter for the cluster to the template.

For a Service, create a template with the alias `kubernetes-service` from `workload`, `-` and `component`.
The values `payments` and `api` give `payments-api`, which must be unique among the Services of its
Namespace.

## Choose inputs

- `resource_id` is the full address of the resource that uses the name, including modules and instance
  keys. The provider can't see this address itself.
- `parameters` should stay the same for the life of the resource. A change replaces the name and usually
  the infrastructure. Keep owner or cost center in tags or labels.
- `resource_type` can replace `template_alias`. It uses the template assigned to that type in the
  Compliance source set as `source_id` in the provider block.

If several states use one Project, [set a prefix](shared-projects.md) before the first apply.

## Read the plan

The plan shows a name if it has a `resource_id` and Link16 can predict it. Otherwise the name is
`(known after apply)`, for example with a shared counter or an unknown parameter.

A plan reserves nothing, but a preview can call the template's external validators. If someone else takes
the planned name before the apply, the apply fails. Plan again to get another name.

To check the names in a saved plan against your Compliance source, run:

```shell
terraform plan -out=tfplan
terraform show -json tfplan | l16 identify check --terraform-plan - --source "<source-id>" \
  --name-attribute 'aws_s3_bucket=bucket' \
  --name-attribute 'kubernetes_namespace_v1=metadata[0].name'
```

The check skips unknown names. Saved plans and state can contain sensitive values, so protect them.

## Keep or release a name

Destroying a `link16_name` releases its name in Link16. To keep the reservation when Terraform stops
managing it, replace the resource with:

```terraform
removed {
  from = link16_name.key_vault

  lifecycle {
    destroy = false
  }
}
```

A reservation doesn't guarantee that the cloud has the name available:

- A soft-deleted Key Vault can still hold its name.
- Another account can take the name of a deleted storage account, or of a deleted S3 bucket in the shared
  namespace. Keep the bucket if the name must stay yours.
