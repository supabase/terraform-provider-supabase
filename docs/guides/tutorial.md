---
page_title: "Getting started with the Supabase provider"
subcategory: ""
description: |-
  Create a Supabase project, import an existing one, manage its settings and mirror them to branches.
---

# Getting started with the Supabase provider

This guide walks through managing Supabase projects with Terraform. By the end, you will have a Terraform configuration that creates (or imports) a project, manages its settings, and applies those settings to your preview branches.

## Before you begin

You need:

- [Terraform](https://developer.hashicorp.com/terraform/install) 1.11 or later installed. The guide uses a [write-only argument](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments) for the database password, which needs 1.11.
- A Supabase account, and the ID of the organization that will own your project.

Applying this guide creates a real Supabase project, which may incur charges. The [Cleaning up](#cleaning-up) section at the end explains how to delete it.

## Setting up a configuration

Create an empty directory for your Terraform configuration. The commands in this guide run from inside it.

1. Create a personal access token in the [Supabase Dashboard](https://supabase.com/dashboard/account/tokens) by going to `Account preferences` > `Access Tokens`.
2. Provide the token to the provider through the `SUPABASE_ACCESS_TOKEN` environment variable. This is the same variable the Supabase CLI reads, so if you already use it, you may have it set.

   ```shell
   export SUPABASE_ACCESS_TOKEN="<your-access-token>"
   ```

   Avoid writing the token in a `.tf` file or saving it to a file next to your configuration, where it can end up in version control. In CI, store it as a secret and expose it as an environment variable.
3. Create `provider.tf` with the following contents.

```terraform
terraform {
  required_version = ">= 1.11"

  required_providers {
    supabase = {
      source  = "supabase/supabase"
      version = "~> 1.0"
    }
  }
}

provider "supabase" {}
```

Run `terraform init` to install the provider. A successful run ends with `Terraform has been successfully initialized!`. Then run `terraform plan` to confirm that Terraform can read your token. With no resources defined yet, it reports `No changes. Your infrastructure matches the configuration.`

## Creating a project

Supabase projects are represented by the [`supabase_project`](https://registry.terraform.io/providers/supabase/supabase/latest/docs/resources/project) resource.

Create a `main.tf` file with the following contents.

```terraform
# Create a project resource
resource "supabase_project" "production" {
  organization_id              = var.organization_id
  name                         = "tf-example"
  database_password_wo         = var.database_password
  database_password_wo_version = 1
  region                       = "ap-southeast-1"
}

# Retrieve the project's API keys (careful with sensitive data!)
data "supabase_apikeys" "production" {
  project_ref = supabase_project.production.id
}

output "publishable_key" {
  value     = data.supabase_apikeys.production.publishable_key
  sensitive = true
}
```

Add variables for the organization ID and the database password in `variables.tf`.

```terraform
variable "organization_id" {
  type = string
}

variable "database_password" {
  type      = string
  sensitive = true
}
```

Your organization ID is the short identifier that follows `/org/` in your organization's dashboard URL (`https://supabase.com/dashboard/org/<organization-id>`), for example `cool-green-pqdr0qc`. You can set it with the `TF_VAR_organization_id` environment variable or in a `terraform.tfvars` file. Terraform's documentation describes these and the other ways to [assign values to input variables](https://developer.hashicorp.com/terraform/language/values/variables#assigning-values-to-root-module-variables). Pass the database password through the `TF_VAR_database_password` environment variable or a secure credentials store rather than writing it in a file.

The project uses `database_password_wo`, a write-only argument: Terraform sends the password to the API but never stores it in the plan or the state. Because Terraform keeps no copy to compare against, `database_password_wo_version` tells it when the password changes. To change the password later, set a new value for the `database_password` variable and increase `database_password_wo_version` (for example, from `1` to `2`), then apply. Changing the value without increasing the version does nothing. If you can't use Terraform 1.11, set the `database_password` argument on the resource instead. It works with every Terraform version, but Terraform stores it in the state in plain text.

The API keys are marked as sensitive, so Terraform hides them in plan output. They are still stored in the Terraform state in plain text, so keep your state in a secured backend. The [`supabase_apikeys`](https://registry.terraform.io/providers/supabase/supabase/latest/docs/data-sources/apikeys) data source also returns `secret_keys`, which hold privileged keys that bypass Row Level Security. Only read them if you need them.

Run `terraform plan` to preview the change. The plan should show `1 to add`, for the project. The data source and output are read after the project exists, so they don't appear in the count.

Next, run `terraform apply` and confirm. Creating a project can take a few minutes. When it finishes, Terraform reports `Apply complete! Resources: 1 added, 0 changed, 0 destroyed.`

### Importing a project

If you have an existing project hosted on Supabase, you can import it into your Terraform state instead of creating a new one. Importing doesn't recreate the project, but applying afterwards can change its database password, as described below.

Edit `main.tf` with the following changes.

```terraform
# Define a linked project variable as user input
variable "linked_project" {
  type = string
}

import {
  to = supabase_project.production
  id = var.linked_project
}

# Import a project resource
resource "supabase_project" "production" {
  organization_id              = var.organization_id
  name                         = "tf-example"
  database_password_wo         = var.database_password
  database_password_wo_version = 1
  region                       = "ap-southeast-1"
}
```

Run `terraform plan`. When Terraform prompts for `linked_project`, enter the reference ID of the existing project you're importing. You can find it in the dashboard under `Project Settings` > `General`. This is separate from the organization ID you set earlier. The plan should show `1 to import` and `1 to change`, for the database password version. Check that it doesn't show the project being replaced or destroyed, then run `terraform apply`. If your local Terraform state is empty, your project is imported from Supabase rather than recreated.

Alternatively, you may use the `terraform import ...` command without editing the resource file. For example, `terraform import supabase_project.production abcdefghijklmnopqrst` will let Terraform import your existing project with reference ID `abcdefghijklmnopqrst`.

~> **Note:** The API never returns a project's database password, so Terraform cannot read it during import. The first `plan` after an import shows a change to `database_password_wo_version`, and applying it **sets the project's database password to the value in your configuration**. Set the `database_password` variable to the project's current password if you don't want it to change.

## Configuring a project

Use the [`supabase_settings`](https://registry.terraform.io/providers/supabase/supabase/latest/docs/resources/settings) resource to manage your project settings. Each group of settings (`api`, `auth`, `database`, `network`, `pooler` and `storage`) is a JSON document, which you write with Terraform's `jsonencode` function. The keys inside each document are the fields of the corresponding [Management API](https://supabase.com/docs/reference/api/introduction) request, so check the API reference for the names and values each one accepts.

Create `settings.tf` with the following contents.

```terraform
# Configure api settings for the project
resource "supabase_settings" "production" {
  project_ref = supabase_project.production.id

  api = jsonencode({
    db_schema            = "public,storage,graphql_public"
    db_extra_search_path = "public,extensions"
    max_rows             = 1000
  })
}
```

Project settings don't exist on their own. They belong to the project referenced by the `project_ref` field, so creating and updating a `supabase_settings` resource are the same operation. Destroying the resource only removes it from Terraform state and leaves the project's settings as they are.

You can declare any subset of the settings in your configuration. The provider sends only the fields you declare when you run `terraform apply`, and settings you leave out aren't managed by Terraform. Applying again is safe, including after the local state is lost.

To see the full list of settings available, import the `supabase_settings` resource for an existing project, for example `terraform import supabase_settings.production <project_ref>`, and inspect the result in the state. Imported settings include read-only values, so remove those from your configuration and keep only the settings you want Terraform to manage.

### Configuring branches

-> **Note:** Branching is available on the Pro plan and above. See [Supabase pricing](https://supabase.com/pricing) for details.

One of the most powerful features of Terraform is the ability to fan out configs to multiple resources. You can easily mirror the configurations of your production project to your branch databases using the `for_each` meta-argument.

Create a `branches.tf` file.

```terraform
variable "project_ref" {
  type = string
}

# Fetch all branches of the project
data "supabase_branch" "all" {
  parent_project_ref = var.project_ref
}

# Mirror the production api settings onto each preview branch
resource "supabase_settings" "branch" {
  for_each = { for b in data.supabase_branch.all.branches : b.project_ref => b }

  project_ref = each.key

  api = supabase_settings.production.api
}
```

The project's reference ID is passed in as a variable, for example with `TF_VAR_project_ref`, and isn't read from `supabase_project.production`. Terraform needs to know the branches before it can plan a `for_each`, and it can't if they depend on a project that is being created or destroyed. You can find the reference ID in the dashboard under `Project Settings` > `General`.

This uses the [`supabase_branch`](https://registry.terraform.io/providers/supabase/supabase/latest/docs/data-sources/branch) data source, which lists the branches that exist when you run Terraform. When you run `terraform apply`, the provider configures every branch of your project to mirror the `api` settings of your production project. Branches created later are picked up the next time you apply.

## Committing your changes

You can commit your `.tf` files and `.terraform.lock.hcl` to Git, and have your CI runner run `terraform apply` when the configuration changes. Pass variables such as the database password to CI through `TF_VAR_*` environment variables.

Don't commit the Terraform state (`terraform.tfstate`) or the `.terraform/` directory. The state contains secrets, including API keys, so store it in a [remote backend](https://developer.hashicorp.com/terraform/language/backend) with access controls when more than one person or CI runner uses the configuration.

## Keeping Terraform in charge

Decide, for each project and setting, whether Terraform manages it. Anything Terraform manages should be changed only in your configuration, and not in the dashboard, the CLI or the API. Changes made elsewhere are overwritten the next time you apply, and in the meantime `terraform plan` reports them as differences from your configuration.

If a plan shows a change you didn't make, find out where it came from before you apply it. Either someone changed the project outside Terraform, or a value in your configuration changed. If the outside change was intended, copy it into your `.tf` files so the configuration matches, and the plan will show no changes.

To stop managing something, remove it from Terraform state without deleting it by running `terraform state rm`, for example `terraform state rm supabase_project.production`, then delete it from your configuration. Settings you don't declare in `supabase_settings` aren't managed, so you can change those in the dashboard without conflict.

## Cleaning up

`terraform destroy` deletes every resource in your configuration. For `supabase_project`, that means **permanently deleting the project and its database**. Read the plan carefully before you confirm, and don't run it against a project you want to keep. To keep a project but stop managing it with Terraform, use `terraform state rm` as described above.

To protect a critical project from being deleted by accident, add a `lifecycle` block with `prevent_destroy = true` inside its `supabase_project` resource.

```terraform
resource "supabase_project" "production" {
  organization_id              = var.organization_id
  name                         = "tf-example"
  database_password_wo         = var.database_password
  database_password_wo_version = 1
  region                       = "ap-southeast-1"

  lifecycle {
    prevent_destroy = true
  }
}
```

Terraform then returns an error for any plan that would destroy or replace the project, including `terraform destroy`. The protection applies only while the block is in your configuration, so it doesn't stop you from deleting the resource block itself. See Terraform's documentation on the [`lifecycle` meta-argument](https://developer.hashicorp.com/terraform/language/meta-arguments/lifecycle#prevent_destroy) for details.

Destroying a `supabase_settings` resource doesn't reset the project's settings, because the API has no way to do that.
