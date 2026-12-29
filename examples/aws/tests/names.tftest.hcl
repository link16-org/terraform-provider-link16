mock_provider "aws" {}
mock_provider "link16" {}

override_resource {
  target = link16_name.bucket
  values = {
    id   = "bucket-id"
    name = "payments-dev-7k2m9"
  }
}

override_resource {
  target = link16_name.role
  values = {
    id   = "role-id"
    name = "role-payments-dev"
  }
}

variables {
  organization_id = "example-organization"
  project_id      = "example-project"
}

run "names" {
  assert {
    condition     = aws_s3_bucket.documents.bucket == "payments-dev-7k2m9"
    error_message = "The bucket does not use its reserved name."
  }

  assert {
    condition     = aws_iam_role.worker.name == "role-payments-dev"
    error_message = "The IAM role does not use its reserved name."
  }
}
