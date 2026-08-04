terraform {
  backend "gcs" {
    prefix = "atlas/terraform/state"
  }
}
