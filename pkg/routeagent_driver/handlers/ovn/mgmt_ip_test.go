/*
SPDX-License-Identifier: Apache-2.0

Copyright Contributors to the Submariner project.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package ovn_test

import (
	"net"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/submariner-io/submariner/pkg/routeagent_driver/handlers/ovn"
	"github.com/vishvananda/netlink"
)

var _ = Describe("SelectMgmtIP", func() {
	addr := func(cidr string) netlink.Addr {
		ip, ipNet, err := net.ParseCIDR(cidr)
		Expect(err).To(Succeed())

		ipNet.IP = ip

		return netlink.Addr{IPNet: ipNet}
	}

	It("should return nil for an empty list", func() {
		Expect(ovn.SelectMgmtIP(nil)).To(BeNil())
	})

	It("should return the only global unicast address", func() {
		Expect(ovn.SelectMgmtIP([]netlink.Addr{addr("10.244.0.2/24")}).String()).To(Equal("10.244.0.2"))
	})

	It("should skip an IPv6 link-local address that comes first", func() {
		ip := ovn.SelectMgmtIP([]netlink.Addr{addr("fe80::1/64"), addr("fd00:10:244::2/64")})
		Expect(ip.String()).To(Equal("fd00:10:244::2"))
	})

	It("should skip an IPv4 link-local address that comes first", func() {
		ip := ovn.SelectMgmtIP([]netlink.Addr{addr("169.254.0.5/16"), addr("10.244.0.2/24")})
		Expect(ip.String()).To(Equal("10.244.0.2"))
	})

	It("should skip addresses without an IPNet", func() {
		ip := ovn.SelectMgmtIP([]netlink.Addr{{}, addr("10.244.0.2/24")})
		Expect(ip.String()).To(Equal("10.244.0.2"))
	})

	It("should return the first global unicast address when there are several", func() {
		ip := ovn.SelectMgmtIP([]netlink.Addr{addr("fe80::1/64"), addr("fd00:10:244::2/64"), addr("fd00:10:244::3/64")})
		Expect(ip.String()).To(Equal("fd00:10:244::2"))
	})

	It("should return nil if there are only link-local addresses", func() {
		Expect(ovn.SelectMgmtIP([]netlink.Addr{addr("fe80::1/64")})).To(BeNil())
	})
})
