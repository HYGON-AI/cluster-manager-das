#!/bin/sh
# Modified by Hygon Information Technology Co., Ltd., 2026.


#
# Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
# See LICENSE for license information.
#

if [ "$WORKLOAD_KIND" != "Authoring" ]; then
  exit 0
fi
. /shared-data/utils.sh
install_if_not_exists openssh-server
if [ $? -eq 0 ]; then
  echo "openssh-server installation succeeded"
else
  echo "openssh-server installation failed"
fi

if ! bash /shared-data/setup-certs/setup.sh >/dev/null; then
  echo "WARNING: enterprise CA installation failed" >&2
fi
