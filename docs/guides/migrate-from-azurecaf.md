---
page_title: "Move from azurecaf"
description: |-
  Move names from azurecaf_name to link16_name without renaming resources.
---

# Move from azurecaf

An `azurecaf_name` resource with a single `result` can become a `link16_name` that keeps its name. You need
Terraform 1.8 or OpenTofu 1.10, or later, and state written by azurecaf 2.0.0.

## 1. Register the names

1. Export the state with `terraform show -json > state.json`. The file can contain sensitive values, so
   protect it and delete it after the import.
2. In Link16, open Compliance and import the file into a Terraform source.
3. Assign a template to each resource type and check the names.
4. Resolve ambiguous names, then register the eligible ones.

Keep names that match no template on azurecaf or write them as literals.

## 2. Move the resource

Replace the `azurecaf_name` block and add a `moved` block:

```terraform
moved {
  from = azurecaf_name.key_vault
  to   = link16_name.key_vault
}

resource "link16_name" "key_vault" {
  template_alias = "azure-key-vault"

  parameters = {
    workload    = "payments"
    environment = "prd"
  }
}
```

Change references from `azurecaf_name.key_vault.result` to `link16_name.key_vault.name`. Keep azurecaf in
`required_providers` until the move is applied.

Leave out `resource_id`. A registered name has none, and adding it later replaces the name. If a later
replacement of the infrastructure keeps the name, a plan check has no key that matches it to its
registration.

## 3. Check the plan

Run `terraform plan` with refresh enabled, which finds the registered name in the provider's Project.

After a move or an import, the plan can show an in-place update of the `link16_name`. It only records the
template selector and the original parameters in the state. Neither the `link16_name` nor a resource that
uses it should be replaced, so don't apply a plan that replaces one.

If the plan can't find exactly one valid registration, it fails. Register the name or import it by ID.

## Import other names

An `azurecaf_name` data source and a resource with several `results` can't be moved. Import each registered
name into a `link16_name` of its own:

```terraform
import {
  to = link16_name.key_vault
  id = "name:kv-paymentsprd-7k2m9"
}
```

If the name is ambiguous, use `id:<name-id>` instead.
