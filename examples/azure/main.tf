terraform {
  required_providers {
    azurerm = {
      source  = "hashicorp/azurerm"
      version = "~> 5.0"
    }
    link16 = {
      source = "link16-org/link16"
    }
  }
}

variable "organization_id" {
  type = string
}

variable "project_id" {
  type = string
}

variable "location" {
  type    = string
  default = "westeurope"
}

variable "resource_group_name" {
  type = string
}

variable "tenant_id" {
  type = string
}

provider "azurerm" {
  features {}
}

provider "link16" {
  organization_id = var.organization_id
  project_id      = var.project_id
}

resource "link16_name" "key_vault" {
  template_alias = "azure-key-vault"
  resource_id    = "azurerm_key_vault.main"

  parameters = {
    workload    = "payments"
    environment = "dev"
  }
}

resource "azurerm_key_vault" "main" {
  name                       = link16_name.key_vault.name
  location                   = var.location
  resource_group_name        = var.resource_group_name
  tenant_id                  = var.tenant_id
  sku_name                   = "standard"
  rbac_authorization_enabled = true

  tags = {
    link16-name-id = link16_name.key_vault.id
  }
}

resource "link16_name" "storage_account" {
  template_alias = "azure-storage-account"
  resource_id    = "azurerm_storage_account.main"

  parameters = {
    workload    = "payments"
    environment = "dev"
  }
}

resource "azurerm_storage_account" "main" {
  name                     = link16_name.storage_account.name
  location                 = var.location
  resource_group_name      = var.resource_group_name
  account_tier             = "Standard"
  account_replication_type = "LRS"

  tags = {
    link16-name-id = link16_name.storage_account.id
  }
}
