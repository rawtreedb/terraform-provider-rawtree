---
page_title: "rawtree_database List Resource - Tinybird RawTree"
subcategory: "Tinybird RawTree"
description: |-
  Finds the databases of a cluster and generates their Terraform configuration.
---

# rawtree_database (List Resource)

Finds the databases of a Tinybird RawTree cluster, so that `terraform query` can generate a `resource` block and an `import` block for each one. It needs Terraform 1.14 or later.

The provider credentials select the cluster, so the `list` block has no arguments. The result does not include the `default` and `system` databases: the API does not let you delete them.

## Example Usage

Put this in a file with the extension `.tfquery.hcl`, in the directory that has your provider configuration:

```hcl
list "rawtree_database" "all" {
  provider = rawtree
}
```

Terraform returns 100 results for each `list` block unless you set `limit`.

```sh
terraform query                                     # shows the databases
terraform query -generate-config-out=databases.tf   # writes resource and import blocks
terraform plan
```

Keep the blocks of the databases that this Terraform state must own, and delete the others. The API does not return `s3_storage.role_arn`, so the generated block has `role_arn = null`: set it before the plan. The first apply then imports each database and records the role ARN in the state without a change to the database.
