---
page_title: "Share a Project between states"
description: |-
  Keep the names of several Terraform states apart in one Link16 Project.
---

# Share a Project between states

Two states can both contain `azurerm_key_vault.main`. Give each state its own stable prefix:

```terraform
provider "link16" {
  resource_id_prefix = "payments/production"
}
```

Link16 then binds the name to `payments/production/azurerm_key_vault.main`.

- The prefix must not be empty, end with a slash or contain control characters. With the address, it can
  have at most 1024 UTF-16 code units.
- Changing the prefix replaces every name that has a `resource_id`.
- The prefix is not part of the name, but it can change the random characters that Link16 generates.
- The prefix doesn't make names unique. Each template keeps names unique either within its own family, which
  includes all its versions, or across the Organization. Pass the environment as a template parameter if
  each environment needs its own name.

A resource or check can use another Project through its own `organization_id` and `project_id`. Imports and
moves always use the Project of the provider block.
