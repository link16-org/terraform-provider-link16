variable "bucket_name" {
  type = string
}

data "link16_name_check" "bucket" {
  template_alias = "s3-bucket"
  name           = var.bucket_name
}

resource "aws_s3_bucket" "documents" {
  bucket = var.bucket_name

  lifecycle {
    precondition {
      condition     = data.link16_name_check.bucket.status == "COMPLIANT"
      error_message = "The bucket name does not follow its template: ${data.link16_name_check.bucket.reason}."
    }
  }
}
