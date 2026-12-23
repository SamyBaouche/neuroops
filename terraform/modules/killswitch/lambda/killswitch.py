"""NeuroOps kill switch.

Deletes every EKS cluster tagged Lifecycle=ephemeral (the demo cluster) and
terminates any EC2 instance left with the same tag. Triggered by:
  - the AWS Budget (SNS) when spend passes the kill threshold,
  - a nightly schedule (EventBridge), in case `make down` was forgotten.

Idempotent: node groups are deleted first (a cluster cannot be deleted while
it has some). If they are not gone before the Lambda times out, the async
retry (or the next run) finishes the job.
"""

import json
import logging
import os
import time

import boto3

log = logging.getLogger()
log.setLevel(logging.INFO)

TAG_KEY = os.environ.get("TAG_KEY", "Lifecycle")
TAG_VALUE = os.environ.get("TAG_VALUE", "ephemeral")
DRY_RUN = os.environ.get("DRY_RUN", "false") == "true"

eks = boto3.client("eks")
ec2 = boto3.client("ec2")


def ephemeral_clusters():
    for page in eks.get_paginator("list_clusters").paginate():
        for name in page["clusters"]:
            tags = eks.describe_cluster(name=name)["cluster"].get("tags", {})
            if tags.get(TAG_KEY) == TAG_VALUE:
                yield name


def delete_cluster(name, deadline):
    groups = eks.list_nodegroups(clusterName=name)["nodegroups"]
    for group in groups:
        status = eks.describe_nodegroup(clusterName=name, nodegroupName=group)["nodegroup"]["status"]
        if status != "DELETING":
            log.info("deleting node group %s/%s", name, group)
            if not DRY_RUN:
                eks.delete_nodegroup(clusterName=name, nodegroupName=group)
    # Wait for the node groups while time remains, then delete the cluster.
    while groups and time.time() < deadline:
        time.sleep(20)
        groups = eks.list_nodegroups(clusterName=name)["nodegroups"]
    if groups:
        raise RuntimeError(f"node groups of {name} still deleting: {groups}; the retry will finish")
    log.info("deleting cluster %s", name)
    if not DRY_RUN:
        eks.delete_cluster(name=name)


def terminate_instances():
    filters = [
        {"Name": f"tag:{TAG_KEY}", "Values": [TAG_VALUE]},
        {"Name": "instance-state-name", "Values": ["pending", "running", "stopping", "stopped"]},
    ]
    ids = [
        i["InstanceId"]
        for page in ec2.get_paginator("describe_instances").paginate(Filters=filters)
        for r in page["Reservations"]
        for i in r["Instances"]
    ]
    if ids:
        log.info("terminating instances %s", ids)
        if not DRY_RUN:
            ec2.terminate_instances(InstanceIds=ids)
    return ids


def handler(event, context):
    log.info("event: %s", json.dumps(event)[:2000])
    # Leave 60 s to finish cleanly before the Lambda timeout.
    deadline = time.time() + context.get_remaining_time_in_millis() / 1000 - 60
    clusters = list(ephemeral_clusters())
    for name in clusters:
        delete_cluster(name, deadline)
    instances = terminate_instances()
    result = {"clusters": clusters, "instances": instances, "dryRun": DRY_RUN}
    log.info("done: %s", result)
    return result
