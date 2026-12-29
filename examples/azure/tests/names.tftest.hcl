mock_provider "azurerm" {}
mock_provider "link16" {}

override_resource {
  target = link16_name.key_vault
  values = {
    id   = "key_vault-id"
    name = "kv-paymentsdev-7k2m9"
  }
}

override_resource {
  target = link16_name.storage_account
  values = {
    id   = "storage_account-id"
    name = "paymentsdev7k2m9"
  }
}

variables {
  organization_id     = "example-organization"
  project_id          = "example-project"
  resource_group_name = "example"
  tenant_id           = "00000000-0000-0000-0000-000000000000"
}

run "names" {
  assert {
    condition     = azurerm_key_vault.main.name == "kv-paymentsdev-7k2m9"
    error_message = "The Key Vault does not use its reserved name."
  }

  assert {
    condition     = azurerm_storage_account.main.name == "paymentsdev7k2m9"
    error_message = "The storage account does not use its reserved name."
  }
}
