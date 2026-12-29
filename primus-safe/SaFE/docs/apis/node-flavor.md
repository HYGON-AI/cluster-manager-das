# NodeFlavor API

## Overview

NodeFlavor defines a node's hardware configuration, such as CPU, HCU device, memory, storage, and network resources. It represents a description of the expected configuration for a node.

For API compatibility, HCU attributes still use the JSON field name `gpu`. Hygon clusters should set `gpu.resourceName` to `hygon.com/hcu`; the extended resource name advertised by the legacy device plugin remains supported only as the legacy compatibility resource key.

## API List

### 1. Create Node Flavor

**Endpoint**: `POST /api/v1/nodeflavors`

**Authentication Required**: Yes

**Request Example**:
```json
{
  "name": "hcu-large",
  "cpu": {
    "product": "HYGON_CPU_MODEL",
    "quantity": "256"
  },
  "gpu": {
    "product": "HYGON_HCU_MODEL",
    "resourceName": "hygon.com/hcu",
    "quantity": "8"
  },
  "memory": "1024Gi",
  "rootDisk": {
    "type": "ssd",
    "quantity": "838Gi",
    "count": 1
  },
  "dataDisk": {
    "type": "nvme",
    "quantity": "3573Gi",
    "count": 8
  },
  "extendedResources": {
    "ephemeral-storage": "838Gi",
    "rdma/hca": "1k"
  }
}
```

**Field Description**:

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| name | string | Yes | Used to generate flavor ID; normalized (e.g., lowercase) |
| cpu.product | string | No | CPU product name, e.g. `HYGON_CPU_MODEL` |
| cpu.quantity | string | Yes | CPU cores (resource.Quantity), e.g. "256" |
| memory | string | Yes | Memory size (resource.Quantity), e.g. "1024Gi" |
| gpu.product | string | No | HCU product name. The field remains `gpu` for API compatibility, e.g. `HYGON_HCU_MODEL` |
| gpu.resourceName | string | Conditionally | Kubernetes device resource name when `gpu` is set. Use `hygon.com/hcu` for Hygon HCU devices; the extended resource name advertised by the legacy device plugin is the legacy compatibility key |
| gpu.quantity | string | Conditionally | HCU device count (resource.Quantity) when `gpu` is set, e.g. "8" |
| rootDisk.type | string | No | Root disk type, e.g. "ssd", "sata", "nvme" |
| rootDisk.quantity | string | Conditionally | Root disk size (resource.Quantity) when rootDisk is set |
| rootDisk.count | int | Conditionally | Number of root disks when rootDisk is set |
| dataDisk.type | string | No | Data disk type, e.g. "nvme" |
| dataDisk.quantity | string | Conditionally | Data disk size (resource.Quantity) when dataDisk is set |
| dataDisk.count | int | Conditionally | Number of data disks when dataDisk is set |
| extendedResources | object | No | Extra resources map: key:string → value:resource.Quantity (e.g. "ephemeral-storage": "838Gi", "rdma/hca": "1k") |

Note:
- If `rootDisk` is provided and `extendedResources["ephemeral-storage"]` is absent, the server auto-fills `ephemeral-storage = rootDisk.quantity * rootDisk.count`.

**Response**: `{ "flavorId": "hcu-large" }`

---

### 2. List Node Flavors

**Endpoint**: `GET /api/v1/nodeflavors`

**Authentication Required**: Yes

**Response Example**:
```json
{
  "totalCount": 3,
  "items": [
    {
      "flavorId": "hcu-large",
      "cpu": {
        "product": "HYGON_CPU_MODEL",
        "quantity": "256"
      },
      "gpu": {
        "product": "HYGON_HCU_MODEL",
        "resourceName": "hygon.com/hcu",
        "quantity": "8"
      },
      "memory": "1024Gi",
      "rootDisk": {
        "type": "ssd",
        "quantity": "838Gi",
        "count": 1
      },
      "dataDisk": {
        "type": "nvme",
        "quantity": "3573Gi",
        "count": 8
      },
      "extendedResources": {
        "ephemeral-storage": "838Gi",
        "rdma/hca": "1k"
      }
    }
  ]
}
```

**Field Description**:

| Field | Type | Description |
|-------|------|-------------|
| totalCount | int | Total number of node flavors |
| flavorId | string | Node flavor ID |

---

Only fields not already covered by "Create Node Flavor" are listed below. Other fields share the same meaning as in the creation request.


### 3. Get Node Flavor Details

**Endpoint**: `GET /api/v1/nodeflavors/{FlavorId}`

**Authentication Required**: Yes

**Response Example**:
```json
{
  "flavorId": "hcu-large",
  "cpu": {
    "product": "HYGON_CPU_MODEL",
    "quantity": "256"
  },
  "gpu": {
    "product": "HYGON_HCU_MODEL",
    "resourceName": "hygon.com/hcu",
    "quantity": "8"
  },
  "memory": "1024Gi",
  "rootDisk": {
    "type": "ssd",
    "quantity": "838Gi",
    "count": 1
  },
  "dataDisk": {
    "type": "nvme",
    "quantity": "3573Gi",
    "count": 8
  },
  "extendedResources": {
    "ephemeral-storage": "838Gi",
    "rdma/hca": "1k"
  }
}
```
**Field Description**:

The fields are consistent with the List response above.

---

### 4. Update Node Flavor

**Endpoint**: `PATCH /api/v1/nodeflavors/{FlavorId}`

**Authentication Required**: Yes

**Request Example**:
```json
{
  "cpu": {
    "product": "HYGON_CPU_MODEL",
    "quantity": "256"
  },
  "memory": "1024Gi",
  "gpu": {
    "product": "HYGON_HCU_MODEL",
    "resourceName": "hygon.com/hcu",
    "quantity": "8"
  },
  "rootDisk": {
    "type": "ssd",
    "quantity": "838Gi",
    "count": 1
  },
  "dataDisk": {
    "type": "nvme",
    "quantity": "3573Gi",
    "count": 8
  },
  "extendedResources": {
    "ephemeral-storage": "838Gi",
    "rdma/hca": "1k"
  }
}
```

**Field Description**:

All fields are optional, only provided fields will be updated

**Response**: 200 OK with no response body

---

### 5. Delete Node Flavor

**Endpoint**: `DELETE /api/v1/nodeflavors/{FlavorId}`

**Authentication Required**: Yes

**Response**: 200 OK with no response body

---

### 6. Get Node Flavor Availability

Returns the actually available portion of resource, with a note that resources may be reserved for the system.

**Endpoint**: `GET /api/v1/nodeflavors/{FlavorId}/avail`

**Authentication Required**: Yes

**Response Example**:
```json
{
    "hygon.com/hcu": 8,
    "cpu": 230,
    "ephemeral-storage": 4113760290816,
    "memory": 1540947014451,
    "rdma/hca": 1000
}
```
