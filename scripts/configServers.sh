#!/bin/bash
set -x
set -euo pipefail

# Configure netdevsim interface pairs connected with direct links.
# The servers (kind worker containers) are connected directly to each other,
# without any switch in between. PTP frames are exchanged over the direct
# links only, so every clock pair that needs to communicate (GM to slave,
# BC master port to downstream slave, ...) must share a link.
#
# Topology (see test/README.md):
#   server 1 (kind-netdevsim-worker):   nic1 = ens1f0, ens1f1 (WPC: DPLL+GNSS)
#                                        nic2 = ens2f0, ens2f1
#   server 2 (kind-netdevsim-worker2):  nic1 = ens3f0, ens3f1, ens3f2 (WPC: DPLL+GNSS, 3 ports)
#                                        nic2 = ens4f0, ens4f1
#   server 3 (kind-netdevsim-worker3):  nic1 = ens5f0  nic2 = ens6f0
#                                        nic3 = ens7f0, ens7f1  nic4 = ens8f0
#
# Links:
#   server1.ens1f0 <--> server2.ens3f0  (GM <-> BC1 slave / OC slave / T-BC receiver)
#   server1.ens2f0 <--> server2.ens3f1  (GM <-> BC2 slave / T-BC transmitter 1)
#   server1.ens1f1 <--> server3.ens5f0  (BC1 master <-> downstream slave 1)
#   server1.ens2f1 <--> server3.ens6f0  (BC2 master <-> downstream slave 2)
#   server2.ens4f0 <--> server3.ens7f0  (GM <-> dual follower port 0)
#   server2.ens4f1 <--> server3.ens7f1  (GM <-> dual follower port 1)
#   server3.ens8f0  <--> server2.ens3f2  (T-BC transmitter 2 <-> downstream slave)
#
# The second and third ports of server2 nic1 (ens3f*) form the 3-port WPC NIC
# required by the T-BC (TelcoBoundaryClock) test mode: a T-BC receiver plus two
# transmitters, all on one WPC NIC, fed by the WPC T-GM on server1 nic1. The
# third T-BC transmitter port links to server3 so a downstream OC can also sync
# to the T-BC (TBCWithSlaves).

# Detect platform architecture and set PCI address prefix
ARCH=$(uname -m)
BUS_NR=$(cat /sys/module/netdevsim/parameters/pci_bus_nr 2>/dev/null || echo 31)
if [[ "$ARCH" == "x86_64" ]]; then
    DOMAIN="0000"
elif [[ "$ARCH" == "aarch64" ]]; then
    DOMAIN="0001"
else
    echo "Unsupported architecture: $ARCH"
    exit 1
fi
PCI_PREFIX=$(printf "%s:%02x" "$DOMAIN" "$BUS_NR")

echo "Detected architecture: $ARCH, using PCI prefix: $PCI_PREFIX"

# Configure netdevsim interface pairs connected with a direct link (ptp1 <----> ptp1)
# ./configpair.sh <port1 id> <port2 id> <if1> <if2> <clk1> <clk2> \
#   <container1> <container2> <pci1> <pci2> [wpc] [wpc2]
#   wpc=1 enables DPLL + GNSS emulation on the port1 (side 1) NIC (WPC NIC).
#   wpc2=1 enables it on the port2 (side 2) NIC.

# TODO: netdevsim needs to implement real PCI address, right now we are reusing the address of existing devices

# Server 1 nic 1 (WPC — grandmaster with DPLL + GNSS) links to Server 2 nic 1.
# Server 2 nic 1 is also a WPC NIC (3 ports): it hosts the T-BC in tbc mode.
./configpair.sh 1 2 ens1f0 ens3f0 1 3 kind-netdevsim-worker kind-netdevsim-worker2 ${PCI_PREFIX}:01.0 ${PCI_PREFIX}:03.0 1 1
./configpair.sh 3 4 ens2f0 ens3f1 2 3 kind-netdevsim-worker kind-netdevsim-worker2 ${PCI_PREFIX}:02.0 ${PCI_PREFIX}:03.1 0 1

# Server 1 nic 1 (WPC) / nic 2 second ports to Server 3 nic 1 / nic 2
./configpair.sh 5 6 ens1f1 ens5f0 1 5 kind-netdevsim-worker kind-netdevsim-worker3 ${PCI_PREFIX}:01.1 ${PCI_PREFIX}:05.0 1
./configpair.sh 7 8 ens2f1 ens6f0 2 6 kind-netdevsim-worker kind-netdevsim-worker3 ${PCI_PREFIX}:02.1 ${PCI_PREFIX}:06.0

# Server 2 nic 2 (both ports share clock 4) to Server 3 nic 3 (both ports share clock 7)
./configpair.sh 9 10 ens4f0 ens7f0 4 7 kind-netdevsim-worker2 kind-netdevsim-worker3 ${PCI_PREFIX}:04.0 ${PCI_PREFIX}:07.0
./configpair.sh 11 12 ens4f1 ens7f1 4 7 kind-netdevsim-worker2 kind-netdevsim-worker3 ${PCI_PREFIX}:04.1 ${PCI_PREFIX}:07.1

# Server 3 nic 4 (clock 8) to Server 2 nic 1 third port (clock 3, WPC).
# The third port gives the T-BC WPC NIC on server 2 (ens3f0 receiver + ens3f1/
# ens3f2 transmitters) a downstream link for optional slaves.
./configpair.sh 13 14 ens8f0 ens3f2 8 3 kind-netdevsim-worker3 kind-netdevsim-worker2 ${PCI_PREFIX}:08.0 ${PCI_PREFIX}:03.2 0 1
