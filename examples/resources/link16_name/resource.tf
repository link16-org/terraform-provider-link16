resource "link16_name" "key_vault" {
  template_alias = "azure-key-vault"
  resource_id    = "azurerm_key_vault.main"

  parameters = {
    workload    = "payments"
    environment = "prd"
  }
}

resource "link16_name" "bucket" {
  for_each = toset(["invoices", "receipts"])

  resource_type = "aws_s3_bucket"
  resource_id   = "aws_s3_bucket.documents[\"${each.key}\"]"

  parameters = {
    workload    = each.key
    environment = "prd"
  }
}
