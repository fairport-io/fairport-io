FROM ubuntu:24.04 AS build
RUN apt update && \
    DEBIAN_FRONTEND=noninteractive apt install -y -qq wget curl gzip util-linux e2fsprogs xfsprogs cloud-guest-utils gdisk parted udev qemu-utils ca-certificates python3 python3-pip jq mdadm nvme-cli lvm2 rsync dosfstools
RUN pip3 install gunicorn --break-system-packages

COPY --chmod=755 worker-os /usr/local/sbin/worker-os

FROM build AS test
RUN nvme version
COPY test-worker-os.sh .
RUN bash test-worker-os.sh /usr/local/sbin/worker-os
