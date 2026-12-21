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
	"testing"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	calicoapi "github.com/projectcalico/api/pkg/apis/projectcalico/v3"
	calicocs "github.com/projectcalico/api/pkg/client/clientset_generated/clientset"
	calicocsfake "github.com/projectcalico/api/pkg/client/clientset_generated/clientset/fake"
	"github.com/submariner-io/admiral/pkg/fake"
	"github.com/submariner-io/admiral/pkg/log/kzerolog"
	"github.com/submariner-io/admiral/pkg/syncer/test"
	"github.com/submariner-io/submariner/pkg/event"
	eventtesting "github.com/submariner-io/submariner/pkg/event/testing"
	"github.com/submariner-io/submariner/pkg/routeagent_driver/handlers/calico"
	tigerav1 "github.com/tigera/operator/api/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
)

type testDriver struct {
	*eventtesting.ControllerSupport
	handler      event.Handler
	dynClient    *dynamicfake.FakeDynamicClient
	calicoClient *calicocsfake.Clientset
}

func newTestDriver() *testDriver {
	t := &testDriver{
		ControllerSupport: eventtesting.NewControllerSupport(),
	}

	BeforeEach(func() {
		t.dynClient = dynamicfake.NewSimpleDynamicClient(scheme.Scheme, &tigerav1.Installation{
			TypeMeta: metav1.TypeMeta{},
			ObjectMeta: metav1.ObjectMeta{
				Name: calico.DefaultInstallationName,
			},
			Spec: tigerav1.InstallationSpec{
				CalicoNetwork: &tigerav1.CalicoNetworkSpec{
					IPPools: []tigerav1.IPPool{
						{
							Encapsulation: tigerav1.EncapsulationNone,
						},
					},
				},
			},
		})

		t.calicoClient = calicocsfake.NewSimpleClientset()
		fake.AddDeleteCollectionReactor(&t.calicoClient.Fake)

		calico.NewClient = func(_ *rest.Config) (calicocs.Interface, error) {
			return t.calicoClient, nil
		}
	})

	return t
}

var _ = BeforeSuite(func() {
	kzerolog.InitK8sLogging()
	Expect(calicoapi.AddToScheme(scheme.Scheme)).To(Succeed())
	Expect(tigerav1.AddToScheme(scheme.Scheme)).To(Succeed())
})

func TestCalico(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Calico Suite")
}

func (t *testDriver) Start(ctx context.Context, handler event.Handler) {
	t.handler = handler
	t.ControllerSupport.Start(ctx, handler)
}

func (t *testDriver) getIPPoolCIDRs(ctx context.Context) []string {
	list, err := t.calicoClient.ProjectcalicoV3().IPPools().List(ctx, metav1.ListOptions{
		LabelSelector: calico.SubmarinerIPPool + "=true",
	})
	Expect(err).To(Succeed())

	cidrs := make([]string, len(list.Items))
	for i := range list.Items {
		cidrs[i] = list.Items[i].Spec.CIDR
	}

	return cidrs
}

func (t *testDriver) ensureNoIPPools(ctx context.Context, subnets ...string) {
	Consistently(ctx, func(ctx context.Context) []string {
		return t.getIPPoolCIDRs(ctx)
	}).ShouldNot(ContainElements(toAny(subnets)...))
}

func (t *testDriver) ensureIPPools(ctx context.Context, subnets ...string) {
	Consistently(ctx, func(ctx context.Context) []string {
		return t.getIPPoolCIDRs(ctx)
	}).Should(ContainElements(toAny(subnets)...))
}

// awaitIPPoolTimeout is Gomega's own default, restated because it has to be
// explicit here: Eventually drops its default timeout when handed a context and
// no explicit one, and this suite does not call
// EnforceDefaultTimeoutsWhenUsingContexts. Left implicit, these waits would poll
// until the spec context is cancelled -- and the lifecycle spec sets no
// SpecTimeout, so that means hanging until the test binary gives up rather than
// failing here.
const awaitIPPoolTimeout = time.Second

func (t *testDriver) awaitIPPools(ctx context.Context, subnets ...string) {
	Eventually(ctx, func(ctx context.Context) []string {
		return t.getIPPoolCIDRs(ctx)
	}, awaitIPPoolTimeout).Should(ContainElements(toAny(subnets)...))
}

func (t *testDriver) awaitNoIPPools(ctx context.Context, subnets ...string) {
	Eventually(ctx, func(ctx context.Context) []string {
		return t.getIPPoolCIDRs(ctx)
	}, awaitIPPoolTimeout).ShouldNot(ContainElements(toAny(subnets)...))
}

func (t *testDriver) getDefaultInstallation(ctx context.Context) *tigerav1.Installation {
	return test.GetResource(ctx, t.dynClient.Resource(calico.InstallationsGVR), &tigerav1.Installation{ObjectMeta: metav1.ObjectMeta{
		Name: calico.DefaultInstallationName,
	}})
}

func (t *testDriver) getDefaultInstallationEncapsulation(ctx context.Context) string {
	installation := t.getDefaultInstallation(ctx)
	Expect(installation.Spec.CalicoNetwork).NotTo(BeNil())
	Expect(installation.Spec.CalicoNetwork.IPPools).NotTo(BeEmpty())

	return installation.Spec.CalicoNetwork.IPPools[0].Encapsulation.String()
}

func (t *testDriver) createSubmarinerGwLBService(ctx context.Context, annotations map[string]string) {
	test.CreateResource(ctx, t.dynClient.Resource(corev1.SchemeGroupVersion.WithResource("services")).Namespace(eventtesting.Namespace),
		&corev1.Service{
			ObjectMeta: metav1.ObjectMeta{
				Name:        calico.GwLBSvcName,
				Annotations: annotations,
			},
		})
}

func toAny(s []string) []any {
	ia := make([]any, len(s))
	for i := range s {
		ia[i] = s[i]
	}

	return ia
}
