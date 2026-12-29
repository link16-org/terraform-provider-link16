terraform {
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 6.0"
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

variable "region" {
  type    = string
  default = "eu-central-1"
}

provider "aws" {
  region = var.region
}

provider "link16" {
  organization_id = var.organization_id
  project_id      = var.project_id
}

resource "link16_name" "bucket" {
  template_alias = "s3-bucket"
  resource_id    = "aws_s3_bucket.documents"

  parameters = {
    workload    = "payments"
    environment = "dev"
  }
}

resource "aws_s3_bucket" "documents" {
  bucket = link16_name.bucket.name

  tags = {
    link16-name-id = link16_name.bucket.id
  }
}

resource "link16_name" "role" {
  template_alias = "iam-role"
  resource_id    = "aws_iam_role.worker"

  parameters = {
    workload    = "payments"
    environment = "dev"
  }
}

resource "aws_iam_role" "worker" {
  name = link16_name.role.name

  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Action    = "sts:AssumeRole"
      Effect    = "Allow"
      Principal = { Service = "ec2.amazonaws.com" }
    }]
  })

  tags = {
    link16-name-id = link16_name.role.id
  }
}
