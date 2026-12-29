---
page_title: "Resolve errors"
description: |-
  Recover from binding conflicts, unknown outcomes and lost access.
---

# Resolve errors

## Resource ID already has a name

If no other state manages the stored name, import it with the ID from the error:

```shell
terraform import '<address>' 'id:<name-id>'
```

If another state owns it, give each state its own [prefix](shared-projects.md).

## Replacement with `create_before_destroy` fails

The old name still holds the `resource_id`. Terraform also uses this order when a dependent resource sets
`create_before_destroy`. Remove the setting or choose a different `resource_id`. The old name stays
reserved.

## Plan is out of date

Nothing was reserved. Plan again and apply the new plan.

## Outcome of the reservation unknown

Link16 may have stored the name. Before another apply:

1. Save the original request as `request.json`, with the request ID, template, version and expected name
   from the error:

   ```json
   {
     "mode": "persist",
     "createOnly": true,
     "requestId": "<request-id>",
     "versionHistoryId": "<template>",
     "version": 3,
     "resourceId": "payments/production/azurerm_key_vault.main",
     "expectedName": "kv-paymentsprd-7k2m9",
     "parameters": {
       "workload": "payments",
       "environment": "prd"
     }
   }
   ```

   Include the prefix in `resourceId`. Omit `resourceId` if you set no `resource_id`, and `expectedName` if
   the error shows it as empty.
2. Send it. The same request ID never reserves a second name:

   ```shell
   curl --fail-with-body \
     -H "Authorization: Bearer $L16_API_KEY" \
     -H "Content-Type: application/json" \
     --data @request.json \
     "$L16_SERVER/api/v1/identify/organizations/<organization-id>/projects/<project-id>/names"
   ```

3. Import the returned name with `terraform import '<address>' 'id:<name-id>'` and plan again.

## Name can't be read or released

The state keeps the name until Link16 confirms its deletion. Restore the
[grants](getting-started.md#connect) and run the operation again.
