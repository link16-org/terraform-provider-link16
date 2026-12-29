terraform {
  required_providers {
    kubernetes = {
      source  = "hashicorp/kubernetes"
      version = "~> 3.0"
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

variable "kube_context" {
  type = string
}

provider "kubernetes" {
  config_path    = "~/.kube/config"
  config_context = var.kube_context
}

provider "link16" {
  organization_id = var.organization_id
  project_id      = var.project_id
}

resource "link16_name" "namespace" {
  template_alias = "kubernetes-namespace"
  resource_id    = "kubernetes_namespace_v1.payments"

  parameters = {
    workload    = "payments"
    environment = "dev"
  }
}

resource "kubernetes_namespace_v1" "payments" {
  metadata {
    name = link16_name.namespace.name

    annotations = {
      "link16.com/name-id" = link16_name.namespace.id
    }
  }
}

resource "link16_name" "service" {
  template_alias = "kubernetes-service"
  resource_id    = "kubernetes_service_v1.api"

  parameters = {
    workload  = "payments"
    component = "api"
  }
}

resource "kubernetes_service_v1" "api" {
  metadata {
    name      = link16_name.service.name
    namespace = kubernetes_namespace_v1.payments.metadata[0].name

    annotations = {
      "link16.com/name-id" = link16_name.service.id
    }
  }

  spec {
    selector = {
      app = "payments-api"
    }

    port {
      port        = 80
      target_port = 8080
    }
  }
}
