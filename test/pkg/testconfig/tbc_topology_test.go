package testconfig

import (
	"strings"
	"testing"

	"github.com/redhat-cne/l2discovery-lib/exports"
	solver "github.com/redhat-cne/l2discovery-lib/pkg/graphsolver"
)

// nicPort describes one netdevsim port of the test-topology helpers below.
type nicPort struct {
	node  string
	iface string
	// phc identifies the shared clock (the netdevsim "clk" group): ports with
	// the same value are on the same NIC (SameNic matches on the PCI slot).
	phc    int
	pciDev string
	// wpc mirrors the post-overlay L2 state of a WPC NIC port: patched E810
	// subsystem, PTP pins.
	wpc bool
	// gnssDevice is set only for the T-GM ports fed by gnss-sim.
	gnssDevice string
}

// buildNetdevsimTopology builds a mock L2Info mirroring the topology created
// by scripts/configServers.sh: direct point-to-point linkPairs between
// netdevsim ports, where SameNic is driven by the shared PCI slot and the
// wpc marker reproduces the state after ApplyIntegratedGnssSimWPCPCIOverlay.
func buildNetdevsimTopology(t *testing.T, ports []nicPort, linkPairs [][2]string) (*mockL2Info, map[string]int) {
	t.Helper()

	index := make(map[string]int)
	ifList := make([]*exports.PtpIf, 0, len(ports))
	for i, p := range ports {
		subsystem := "netdevsim"
		pins := false
		if p.wpc {
			subsystem = solver.WPCNICSubsystemID + " (gnss-sim CI)"
			pins = true
		}
		iface := &exports.PtpIf{
			IfClusterIndex: exports.IfClusterIndex{NodeName: p.node, InterfaceName: p.iface},
			Iface: exports.Iface{
				IfName: p.iface,
				IfPci:  exports.PCIAddress{Device: p.pciDev, Subsystem: subsystem},
				IfPTPCaps: exports.PTPCaps{
					HwRx: true, HwTx: true, HwRawClock: true,
					PhcIndex:   p.phc,
					HasPtpPins: pins,
					GnssDevice: p.gnssDevice,
				},
			},
		}
		ifList = append(ifList, iface)
		index[p.node+"/"+p.iface] = i
	}

	lans := make([][]int, 0, len(linkPairs))
	for _, pair := range linkPairs {
		i, ok1 := index[pair[0]]
		j, ok2 := index[pair[1]]
		if !ok1 || !ok2 {
			t.Fatalf("link pair references unknown interface: %v", pair)
		}
		lans = append(lans, []int{i, j})
	}
	return &mockL2Info{ifList: ifList, lans: &lans}, index
}

// netdevsimPortNames returns node/iface for a solution index.
func mockPortName(mock *mockL2Info, idx int) string {
	p := mock.GetPtpIfList()[idx]
	return p.NodeName + "/" + p.IfName
}

// tbcPorts describes the netdevsim topology after the 3-port WPC T-BC NIC
// change: worker1 nic1 is the WPC T-GM (gnss-sim fed), worker2 nic1 is the
// 3-port WPC T-BC NIC, and every port of a NIC shares one clock.
func tbcPorts() []nicPort {
	const (
		worker  = "kind-netdevsim-worker"
		worker2 = "kind-netdevsim-worker2"
		worker3 = "kind-netdevsim-worker3"
	)
	return []nicPort{
		// worker1 nic1 (WPC T-GM, PCI slot 01) / nic2 (slot 02)
		{node: worker, iface: "ens1f0", phc: 1, pciDev: "0000:1f:01", wpc: true, gnssDevice: "gnss0"},
		{node: worker, iface: "ens1f1", phc: 1, pciDev: "0000:1f:01", wpc: true, gnssDevice: "gnss0"},
		{node: worker, iface: "ens2f0", phc: 2, pciDev: "0000:1f:02"},
		{node: worker, iface: "ens2f1", phc: 2, pciDev: "0000:1f:02"},
		// worker2 nic1 (WPC T-BC NIC, PCI slot 03) / nic2 (slot 04)
		{node: worker2, iface: "ens3f0", phc: 3, pciDev: "0000:1f:03", wpc: true},
		{node: worker2, iface: "ens3f1", phc: 3, pciDev: "0000:1f:03", wpc: true},
		{node: worker2, iface: "ens3f2", phc: 3, pciDev: "0000:1f:03", wpc: true},
		{node: worker2, iface: "ens4f0", phc: 4, pciDev: "0000:1f:04"},
		{node: worker2, iface: "ens4f1", phc: 4, pciDev: "0000:1f:04"},
		// worker3 nic1 (slot 05), nic2 (slot 06), nic3 (slot 07), nic4 (slot 08)
		{node: worker3, iface: "ens5f0", phc: 5, pciDev: "0000:1f:05"},
		{node: worker3, iface: "ens6f0", phc: 6, pciDev: "0000:1f:06"},
		{node: worker3, iface: "ens7f0", phc: 7, pciDev: "0000:1f:07"},
		{node: worker3, iface: "ens7f1", phc: 7, pciDev: "0000:1f:07"},
		{node: worker3, iface: "ens8f0", phc: 8, pciDev: "0000:1f:08"},
	}
}

// pointToPointLinks mirrors the links configured by scripts/configServers.sh.
func pointToPointLinks() [][2]string {
	const (
		worker  = "kind-netdevsim-worker"
		worker2 = "kind-netdevsim-worker2"
		worker3 = "kind-netdevsim-worker3"
	)
	return [][2]string{
		{worker + "/ens1f0", worker2 + "/ens3f0"},
		{worker + "/ens2f0", worker2 + "/ens3f1"},
		{worker + "/ens1f1", worker3 + "/ens5f0"},
		{worker + "/ens2f1", worker3 + "/ens6f0"},
		{worker2 + "/ens4f0", worker3 + "/ens7f0"},
		{worker2 + "/ens4f1", worker3 + "/ens7f1"},
		{worker3 + "/ens8f0", worker2 + "/ens3f2"},
	}
}

func solveTBCProblem(t *testing.T, mock *mockL2Info) [][]int {
	t.Helper()

	solver.GlobalConfig.SetL2Config(mock)
	initProblemStatements()
	solver.GlobalConfig.Run(AlgoTelcoBCString)
	solutions := solver.GlobalConfig.GetSolutions()
	if solutions[AlgoTelcoBCString] == nil {
		t.Fatal("solver has no solution slot for the TBC problem")
	}
	return *solutions[AlgoTelcoBCString]
}

// TestTBCProblemSolvesOnThreePortWPCNic pins the netdevsim topology change
// that makes tbc mode solvable: the T-BC receiver and both transmitters on
// worker2's 3-port WPC NIC, fed by the gnss-sim-anchored WPC T-GM on worker1.
func TestTBCProblemSolvesOnThreePortWPCNic(t *testing.T) {
	mock, _ := buildNetdevsimTopology(t, tbcPorts(), pointToPointLinks())
	solutions := solveTBCProblem(t, mock)
	if len(solutions) == 0 {
		t.Fatal("no TBC solution found on the 3-port WPC T-BC NIC topology")
	}

	roles := *data.testClockRolesAlgoMapping[AlgoTelcoBCString]
	solution := solutions[0]
	nameOf := func(role TestIfClockRoles) string {
		return mockPortName(mock, solution[roles[int(role)]])
	}

	receiver := nameOf(BC1Slave)
	gm := nameOf(Grandmaster)
	sibling := nameOf(GrandmasterSibling)
	if receiver != "kind-netdevsim-worker2/ens3f0" {
		t.Errorf("T-BC receiver = %q, want kind-netdevsim-worker2/ens3f0", receiver)
	}
	if gm != "kind-netdevsim-worker/ens1f0" {
		t.Errorf("local T-GM anchor = %q, want kind-netdevsim-worker/ens1f0 (the only GNSS-fed port)", gm)
	}
	if sibling != "kind-netdevsim-worker/ens1f1" {
		t.Errorf("local T-GM sibling = %q, want kind-netdevsim-worker/ens1f1", sibling)
	}

	// Both transmitters must be the remaining ports of the receiver's WPC NIC.
	transmitters := map[string]bool{
		nameOf(BC1Master): true,
		nameOf(BC2Master): true,
	}
	wantTransmitters := map[string]bool{
		"kind-netdevsim-worker2/ens3f1": true,
		"kind-netdevsim-worker2/ens3f2": true,
	}
	for name := range transmitters {
		if !wantTransmitters[name] {
			t.Errorf("unexpected T-BC transmitter port %q, want %v", name, wantTransmitters)
		}
	}
	if len(transmitters) != len(wantTransmitters) {
		t.Errorf("T-BC transmitters = %v, want %v", transmitters, wantTransmitters)
	}

	// Every solution must keep the T-GM off the T-BC node: no port of the
	// worker2 WPC NIC carries a GNSS device, so the GNSS-requiring slot can
	// only be satisfied by worker1's gnss-sim-fed anchor.
	for _, sol := range solutions {
		if port := mock.GetPtpIfList()[sol[roles[int(Grandmaster)]]]; port.NodeName == "kind-netdevsim-worker2" {
			t.Errorf("TBC solution anchors the T-GM on the T-BC node: %s%s", port.NodeName, "/"+port.IfName)
		}
	}
}

// TestTBCProblemUnsolvableOnTwoPortWpcNic documents why the third T-BC port
// exists: before worker2 nic1 gained ens3f2 (and WPC identity), the TBC
// problem could not be satisfied at all and tbc runs failed at discovery.
func TestTBCProblemUnsolvableOnTwoPortWpcNic(t *testing.T) {
	oldPorts := make([]nicPort, 0, len(tbcPorts()))
	for _, p := range tbcPorts() {
		if p.iface == "ens8f0" || p.iface == "ens3f2" {
			continue // the pre-3-port topology had no third T-BC NIC port
		}
		clone := p
		if p.phc == 3 {
			clone.wpc = false // and the worker2 NIC had no WPC identity
		}
		oldPorts = append(oldPorts, clone)
	}
	var oldLinks [][2]string
	for _, l := range pointToPointLinks() {
		if strings.HasSuffix(l[0], "ens8f0") || strings.HasSuffix(l[1], "ens3f2") {
			continue
		}
		oldLinks = append(oldLinks, l)
	}

	mock, _ := buildNetdevsimTopology(t, oldPorts, oldLinks)
	solutions := solveTBCProblem(t, mock)
	if len(solutions) != 0 {
		t.Fatalf("TBC problem unexpectedly solvable on the pre-change topology: %v", solutions[0])
	}
}
