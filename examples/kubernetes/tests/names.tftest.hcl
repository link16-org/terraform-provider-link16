mock_provider "kubernetes" {}
mock_provider "link16" {}

override_resource {
  target = link16_name.namespace
  values = {
    id   = "namespace-id"
    name = "payments-dev"
  }
}

override_resource {
  target = link16_name.service
  values = {
    id   = "service-id"
    name = "payments-api"
  }
}

variables {
  organization_id = "example-organization"
  project_id      = "example-project"
  kube_context    = "example"
}

run "names" {
  assert {
    condition     = kubernetes_namespace_v1.payments.metadata[0].name == "payments-dev"
    error_message = "The Namespace does not use its reserved name."
  }

  assert {
    condition     = kubernetes_service_v1.api.metadata[0].name == "payments-api"
    error_message = "The Service does not use its reserved name."
  }

  assert {
    condition     = kubernetes_service_v1.api.metadata[0].namespace == "payments-dev"
    error_message = "The Service is not in the named Namespace."
  }
}
