---
page_title: "rawtree_workflow List Resource - Tinybird RawTree"
subcategory: "Tinybird RawTree"
description: |-
  Finds the workflows of a cluster and generates their Terraform configuration.
---

# rawtree_workflow (List Resource)

Finds the workflows of a Tinybird RawTree cluster, so that `terraform query` can generate a `resource` block and an `import` block for each one. It needs Terraform 1.14 or later.

The provider credentials select the cluster, so the `list` block has no arguments.

## Example Usage

Put this in a file with the extension `.tfquery.hcl`, in the directory that has your provider configuration:

```hcl
list "rawtree_workflow" "all" {
  provider = rawtree
}
```

Terraform returns 100 results for each `list` block unless you set `limit`.

```sh
terraform query                                     # shows the workflows
terraform query -generate-config-out=workflows.tf   # writes resource and import blocks
terraform plan
```

Keep the blocks of the workflows that this Terraform state must own, and delete the others. Terraform does not write sensitive values, so each HTTP sink in the generated block has `url = null` and `headers = null`: set them before the plan. The API does not return header values, so the first apply imports each workflow and sends the configured header values once.
