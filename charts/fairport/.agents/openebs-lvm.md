# Enable OpenEBS LVM in Fairport

## Objective

Enable LVM LocalPV alongside HostPath.

## Agent Plan

Check the chart builds and verify the installer renders both provisioners
without adding a second snapshot controller.

## Agent Implementation Details

Fairport 1.1.10 pins the OpenEBS wrapper at 4.6.2. Both chart builds and
tests passed. The installer rendered both provisioners.
