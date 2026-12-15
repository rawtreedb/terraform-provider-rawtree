---
page_title: "Start with the provider"
subcategory: ""
description: |-
  How to start if you already have a Tinybird RawTree cluster, and how to start if Terraform creates it.
---

# Start with the provider

There are two ways to start. Most users are in the first one: the cluster exists, because the console created it at sign-up.

## You already have a cluster

You do not need to import the cluster to manage what is in it. An API key is sufficient.

1. In the console, open **API keys** and create a key that can create databases.
2. Give the key to the provider. The key selects its organization and cluster.

```hcl
terraform {
  required_providers {
    rawtree = {
      source  = "rawtreedb/rawtree"
      version = "~> 0.6"
    }
  }
}

provider "rawtree" {} # reads RAWTREE_API_KEY
```

3. Add new resources: [`rawtree_database`](https://registry.terraform.io/providers/rawtreedb/rawtree/latest/docs/resources/database), [`rawtree_table`](https://registry.terraform.io/providers/rawtreedb/rawtree/latest/docs/resources/table), [`rawtree_api_key`](https://registry.terraform.io/providers/rawtreedb/rawtree/latest/docs/resources/api_key), [`rawtree_workflow`](https://registry.terraform.io/providers/rawtreedb/rawtree/latest/docs/resources/workflow). This works in CI.

### Import the existing databases and workflows with `terraform query`

`terraform query` finds the databases and workflows of the cluster and writes their `resource` and `import` blocks. It needs Terraform 1.14 or later.

1. Put this in a file with the extension `.tfquery.hcl`, next to the provider configuration:

```hcl
# all.tfquery.hcl
list "rawtree_database" "all" {
  provider = rawtree
}

list "rawtree_workflow" "all" {
  provider = rawtree
}
```

2. Look at what exists. This command only reads:

```sh
terraform query
```

```
list.rawtree_database.all   id=analytics   analytics
list.rawtree_workflow.all   id=1fb2da7b-2e00-464f-8065-0bf6806767f1   alerts
```

3. Write the blocks to a new file:

```sh
terraform query -generate-config-out=generated.tf
```

For each object, the file has a `resource` block and an `import` block:

```hcl
resource "rawtree_database" "all_0" {
  provider = rawtree
  name     = "analytics"
}

import {
  to       = rawtree_database.all_0
  provider = rawtree
  identity = {
    id = "analytics"
  }
}
```

4. Edit `generated.tf`:

   - Delete the blocks of the objects that this Terraform state must not own.
   - Give the resources better names than `all_0`. Change the name in the `resource` block and in the `to` line of its `import` block.
   - Set the values that the file has as `null`, because the API does not return them or because they are sensitive: `s3_storage.role_arn` of a database, and `url` and `headers` of each HTTP sink of a workflow.

5. Plan and apply. The plan must show imports and no additions or deletions:

```sh
terraform plan    # Plan: 2 to import, 0 to add, 1 to change, 0 to destroy.
terraform apply
```

   A change in that plan is the role ARN or the header values that you set in step 4: the first apply stores them. After the apply, you can delete the `import` blocks.

The database list does not include `default` and `system`, because the API does not let you delete them. Terraform returns 100 results for each `list` block unless you set `limit`.

### Import tables and API keys

`terraform query` does not find tables and API keys. Write the `resource` block, then import each one. The resource pages give the ID format.

```sh
terraform import rawtree_table.events analytics/events
```

### Import the cluster itself (optional)

Do this only if Terraform must also manage the name, the idle timeout or the deletion of the cluster. It needs an access token of an organization administrator, not an API key, so it does not work in CI. See [Credentials](https://registry.terraform.io/providers/rawtreedb/rawtree/latest/docs#credentials).

```sh
rtree login
rtree cluster list                               # shows the cluster ID
terraform import rawtree_cluster.main <cluster-id>
```

The import fills the region, replicas and sizes from the API. Terraform can delete imported clusters. To block planned deletion and replacement, add [`prevent_destroy`](https://developer.hashicorp.com/terraform/language/meta-arguments/lifecycle#prevent_destroy) to the resource lifecycle. The rule only applies while the resource block remains in your configuration.

## Terraform creates the cluster

A cluster needs an access token of an organization administrator. The token expires after 15 minutes and the provider does not refresh it, so run this part from a workstation, with a new token.

```hcl
provider "rawtree" {
  organization = "my-org" # reads RAWTREE_ACCESS_TOKEN
}

resource "rawtree_cluster" "main" {
  name      = "analytics"
  region_id = "<region-id>" # rtree cluster regions
  replicas  = 2
  min_size  = "2:8"         # rtree cluster sizes
}
```

Keep the cluster in its own Terraform configuration, apart from the databases, tables and workflows:

- The cluster configuration needs a person and an access token. You apply it only a few times.
- The data configuration needs only an API key and can run in CI. When the cluster is ready, create an API key for it in the console and continue with [You already have a cluster](#you-already-have-a-cluster).

Connectors, service accounts and federation resources also need the access token. Put them with the cluster configuration.
