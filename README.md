# Supabase Terraform Provider

![OSS Lifecycle](https://img.shields.io/osslifecycle/supabase/terraform-provider-supabase?logo=supabase)
[![CI](https://github.com/supabase/terraform-provider-supabase/actions/workflows/test.yml/badge.svg?branch=main)](https://github.com/supabase/terraform-provider-supabase/actions/workflows/test.yml)
[![Terraform Registry](https://img.shields.io/github/v/release/supabase/terraform-provider-supabase?color=5e4fe3&label=Terraform%20Registry&logo=terraform&sort=semver)](https://registry.terraform.io/providers/supabase/supabase/latest)
[![License: MIT](https://img.shields.io/github/license/supabase/terraform-provider-supabase)](LICENSE)

**The Supabase provider is currently under active development and is considered Beta quality.**

_During this period of active development contributions may be slower to be reviewed, and all breaking changes are being held for the next major release._

The [Supabase Provider](https://registry.terraform.io/providers/supabase/supabase/latest/docs) allows Terraform to manage resources hosted on the [Supabase](https://supabase.com/) platform: projects, settings, branches, Edge Functions and more.

📄 Read the [documentation](https://registry.terraform.io/providers/supabase/supabase/latest/docs)

🧭 Follow the [step-by-step tutorial](https://registry.terraform.io/providers/supabase/supabase/latest/docs/guides/tutorial)

❓ Questions or bugs? Open an [issue](https://github.com/supabase/terraform-provider-supabase/issues). For a security problem, follow the [security policy](https://github.com/supabase/terraform-provider-supabase/security/policy) instead.

🔧 Want to contribute? Read [CONTRIBUTING.md](CONTRIBUTING.md)

## Using the provider

Install the provider from the [Terraform Registry](https://registry.terraform.io/providers/supabase/supabase/latest) by adding the following block to your Terraform configuration.

```hcl
terraform {
  required_providers {
    supabase = {
      source  = "supabase/supabase"
      version = "~> 1.0"
    }
  }
}
```

The recommended minimum version of [Terraform](https://developer.hashicorp.com/terraform/install) is 1.11.

The provider needs a personal access token. It reads one from the `SUPABASE_ACCESS_TOKEN` environment variable, or you can set `access_token` in the `provider "supabase"` block (avoid committing a literal token). The [documentation](https://registry.terraform.io/providers/supabase/supabase/latest/docs) explains how to create one, and the [tutorial](https://registry.terraform.io/providers/supabase/supabase/latest/docs/guides/tutorial) walks through creating or importing a project.

## Developing the provider

You need the Go version in [`.go-version`](.go-version), [make](https://www.gnu.org/software/make/), [Terraform](https://developer.hashicorp.com/terraform/install) and [golangci-lint](https://golangci-lint.run/welcome/install/). The most common commands are:

```shell
make build   # build the provider
make test    # run the unit tests
make testacc # run the live acceptance tests: scope with TESTARGS="-run <pattern>" (needs SUPABASE_ACCESS_TOKEN and ORGANIZATION_ID)
make check   # lint, test and regenerate the docs: run this before opening a pull request
```

[CONTRIBUTING.md](CONTRIBUTING.md) covers running acceptance tests, trying your build with Terraform and the pull request process. The instructions for AI coding agents are in [AGENTS.md](AGENTS.md), and maintainers cut releases as described in [RELEASING.md](RELEASING.md).

## License

This software is distributed under the terms of the MIT license, see [LICENSE](LICENSE) for details.
