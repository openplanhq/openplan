# A template that needs no cloud account, for checking a run end to end in a
# cloud session: it downloads one provider and makes one resource that exists
# only in state.
terraform {
  required_providers {
    random = {
      source  = "hashicorp/random"
      version = "~> 3.6"
    }
  }
}

variable "length" {
  type        = number
  default     = 2
  description = "How many words the name has."
}

resource "random_pet" "name" {
  length = var.length
}

output "name" {
  value = random_pet.name.id
}
