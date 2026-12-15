variable "region" {
  description = "Region of the state bucket. backend.hcl carries it to every module. Need not match where openplan runs."
  type        = string
  default     = "eu-central-1"
}

variable "name" {
  description = "Prefix for the bucket name and the Project tag."
  type        = string
  default     = "openplan"
}
