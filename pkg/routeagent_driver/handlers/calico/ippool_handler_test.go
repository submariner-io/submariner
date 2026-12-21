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

package calico_test

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	calicoapi "github.com/projectcalico/api/pkg/apis/projectcalico/v3"
	"github.com/submariner-io/submariner/pkg/event/testing"
	"github.com/submariner-io/submariner/pkg/routeagent_driver/handlers/calico"
	tigerav1 "github.com/tigera/operator/api/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

var _ = Describe("IPPool Handler", func() {
	t := newTestDriver()

	JustBeforeEach(func(ctx context.Context) {
		t.Start(ctx, calico.NewCalicoIPPoolHandler(nil, testing.Namespace, t.dynClient))
	})

	When("remote Endpoints are created and deleted", func() {
		It("should create and delete IPPools", func(ctx context.Context) {
			subnets1 := []string{"192.0.2.0/24", "192.0.3.0/24"}
			remoteEP1 := t.CreateEndpoint(ctx, testing.NewEndpoint("remote-cluster1", "host", subnets1...))
			t.ensureNoIPPools(ctx, subnets1...)

			localEP := t.CreateLocalHostEndpoint(ctx)
			t.awaitIPPools(ctx, subnets1...)

			// Ensure it handles existing IPPools.
			Expect(t.handler.RemoteEndpointCreated(remoteEP1)).To(Succeed())

			t.DeleteEndpoint(ctx, remoteEP1.Name)
			t.awaitNoIPPools(ctx, subnets1...)

			subnets2 := []string{"192.0.4.0/24"}
			remoteEP2 := t.CreateEndpoint(ctx, testing.NewEndpoint("remote-cluster1", "host", subnets2...))
			t.awaitIPPools(ctx, subnets2...)

			t.DeleteEndpoint(ctx, localEP.Name)

			t.DeleteEndpoint(ctx, remoteEP2.Name)
			t.ensureIPPools(ctx, subnets2...)
		})
	})

	When("the platform is not ROKS", func() {
		Context("because the Submariner GW load balancer is not deployed", func() {
			It("should not update the default Installation's Encapsulation", func(ctx context.Context) {
				Expect(t.getDefaultInstallationEncapsulation(ctx)).Should(Equal(tigerav1.EncapsulationNone.String()))
			})
		})

		Context("because the Submariner GW load balancer does not have the ROKS annotation", func() {
			BeforeEach(func(ctx context.Context) {
				t.createSubmarinerGwLBService(ctx, map[string]string{})
			})

			It("should not update the default Installation's Encapsulation", func(ctx context.Context) {
				Expect(t.getDefaultInstallationEncapsulation(ctx)).Should(Equal(tigerav1.EncapsulationNone.String()))
			})
		})
	})

	When("the platform is ROKS", func() {
		BeforeEach(func(ctx context.Context) {
			t.createSubmarinerGwLBService(ctx, map[string]string{calico.GwLBSvcROKSAnnotation: "foo"})
		})

		It("should update the default Installation's Encapsulation to IPIP", func(ctx context.Context) {
			Expect(t.getDefaultInstallationEncapsulation(ctx)).Should(Equal(tigerav1.EncapsulationIPIP.String()))
		})

		It("should set the Submariner annotations on the default Installation", func(ctx context.Context) {
			Expect(t.getDefaultInstallation(ctx).Annotations).To(
				And(HaveKey(calico.SubmarinerManagedLabel), HaveKey(calico.SubmarinerPrevEncapsulation)))
		})
	})

	Context("on Uninstall", func() {
		BeforeEach(func(ctx context.Context) {
			_, err := t.calicoClient.ProjectcalicoV3().IPPools().Create(ctx, &calicoapi.IPPool{
				ObjectMeta: metav1.ObjectMeta{
					Name:   "pool1",
					Labels: map[string]string{calico.SubmarinerIPPool: "true"},
				},
			}, metav1.CreateOptions{})
			Expect(err).To(Succeed())

			_, err = t.calicoClient.ProjectcalicoV3().IPPools().Create(ctx, &calicoapi.IPPool{
				ObjectMeta: metav1.ObjectMeta{
					Name:   "pool2",
					Labels: map[string]string{calico.SubmarinerIPPool: "true"},
				},
			}, metav1.CreateOptions{})
			Expect(err).To(Succeed())
		})

		JustBeforeEach(func(ctx context.Context) {
			Expect(t.handler.Uninstall(ctx)).To(Succeed())
		})

		It("should delete all IPPools", func(ctx context.Context) {
			list, err := t.calicoClient.ProjectcalicoV3().IPPools().List(ctx, metav1.ListOptions{
				LabelSelector: calico.SubmarinerIPPool + "=true",
			})
			Expect(err).To(Succeed())
			Expect(list.Items).To(BeEmpty())
		})

		Context("and the platform is ROKS", func() {
			BeforeEach(func(ctx context.Context) {
				t.createSubmarinerGwLBService(ctx, map[string]string{calico.GwLBSvcROKSAnnotation: "foo"})
			})

			It("should reset the default Installation's Encapsulation", func(ctx context.Context) {
				Expect(t.getDefaultInstallationEncapsulation(ctx)).Should(Equal(tigerav1.EncapsulationNone.String()))
			})

			It("should remove the Submariner annotations on the default Installation", func(ctx context.Context) {
				Expect(t.getDefaultInstallation(ctx).Annotations).NotTo(
					Or(HaveKey(calico.SubmarinerManagedLabel), HaveKey(calico.SubmarinerPrevEncapsulation)))
			})
		})
	})
})
