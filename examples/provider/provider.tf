terraform {
  required_providers {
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

variable "source_id" {
  description = "Terraform source in Compliance that assigns templates to resource types."
  type        = string
}

provider "link16" {
  server             = "https://link16.example.com"
  organization_id    = var.organization_id
  project_id         = var.project_id
  source_id          = var.source_id
  resource_id_prefix = "payments/production"
}
