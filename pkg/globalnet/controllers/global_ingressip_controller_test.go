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

package controllers_test

import (
	"context"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/submariner-io/admiral/pkg/fake"
	"github.com/submariner-io/admiral/pkg/ipam"
	"github.com/submariner-io/admiral/pkg/syncer"
	testutil "github.com/submariner-io/admiral/pkg/test"
	submarinerv1 "github.com/submariner-io/submariner/pkg/apis/submariner.io/v1"
	"github.com/submariner-io/submariner/pkg/globalnet/chains"
	"github.com/submariner-io/submariner/pkg/globalnet/controllers"
	"github.com/submariner-io/submariner/pkg/globalnet/metrics"
	"github.com/submariner-io/submariner/pkg/packetfilter"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

var _ = Describe("GlobalIngressIP controller", func() {
	t := newGlobalIngressIPControllerDriver()

	podIP := "10.1.2.3"

	clusterIPServiceIngress := &submarinerv1.GlobalIngressIP{
		ObjectMeta: metav1.ObjectMeta{
			Name: globalIngressIPName,
		},
		Spec: submarinerv1.GlobalIngressIPSpec{
			Target: submarinerv1.ClusterIPService,
			ServiceRef: &corev1.LocalObjectReference{
				Name: "nginx",
			},
		},
	}

	headlessServiceIngress := &submarinerv1.GlobalIngressIP{
		ObjectMeta: metav1.ObjectMeta{
			Name: globalIngressIPName,
			Annotations: map[string]string{
				"submariner.io/headless-svc-pod-ip": podIP,
			},
		},
		Spec: submarinerv1.GlobalIngressIPSpec{
			Target: submarinerv1.HeadlessServicePod,
			ServiceRef: &corev1.LocalObjectReference{
				Name: "db-service",
			},
			PodRef: &corev1.LocalObjectReference{
				Name: "pod-1",
			},
		},
	}

	awaitHeadlessServicePodRules := func(ip string) {
		t.awaitPodEgressRules(podIP, ip)
		t.awaitPodIngressRules(podIP, ip)
	}

	awaitNoHeadlessServicePodRules := func(ip string) {
		t.awaitNoPodEgressRules(podIP, ip)
		t.awaitNoPodIngressRules(podIP, ip)
	}

	endpointsIP := "10.4.5.6"

	headlessServiceWithoutSelectorIngress := &submarinerv1.GlobalIngressIP{
		ObjectMeta: metav1.ObjectMeta{
			Name: globalIngressIPName,
			Annotations: map[string]string{
				"submariner.io/headless-svc-endpoints-ip": endpointsIP,
			},
		},
		Spec: submarinerv1.GlobalIngressIPSpec{
			Target: submarinerv1.HeadlessServiceEndpoints,
			ServiceRef: &corev1.LocalObjectReference{
				Name: "db-service",
			},
		},
	}

	awaitHeadlessServiceEndpointsRules := func(ip string) {
		t.awaitEndpointsEgressRules(endpointsIP, ip)
		t.awaitEndpointsIngressRules(endpointsIP, ip)
	}

	awaitNoHeadlessServiceEndpointsRules := func(ip string) {
		t.awaitNoEndpointsEgressRules(endpointsIP, ip)
		t.awaitNoEndpointsIngressRules(endpointsIP, ip)
	}

	When("a GlobalIngressIP for a cluster IP Service is created", func() {
		testGlobalIngressIPCreatedClusterIPSvc(t, clusterIPServiceIngress)
	})

	When("a GlobalIngressIP for a headless Service is created", func() {
		testGlobalIngressIPCreatedHeadlessSvc(t, headlessServiceIngress, awaitHeadlessServicePodRules, awaitNoHeadlessServicePodRules, podIP)
	})

	When("a GlobalIngressIP for a cluster IP Service exists on startup", func() {
		testExistingGlobalIngressIPClusterIPSvc(t, clusterIPServiceIngress)
	})

	When("a GlobalIngressIP for a headless Service exists on startup", func() {
		testExistingGlobalIngressIPHeadlessSvc(t, headlessServiceIngress, awaitHeadlessServicePodRules)
	})

	When("a GlobalIngressIP for a headless Service without selector is created", func() {
		testGlobalIngressIPCreatedHeadlessSvc(t, headlessServiceWithoutSelectorIngress, awaitHeadlessServiceEndpointsRules,
			awaitNoHeadlessServiceEndpointsRules, endpointsIP)
	})
})

func testGlobalIngressIPCreatedClusterIPSvc(t *globalIngressIPControllerTestDriver, ingressIP *submarinerv1.GlobalIngressIP) {
	var service *corev1.Service

	BeforeEach(func() {
		service = newClusterIPService()
	})

	JustBeforeEach(func(ctx context.Context) {
		t.createService(ctx, service)
		t.createGlobalIngressIP(ctx, ingressIP)
	})

	It("should create an internal submariner service with an allocated global IP", func(ctx context.Context) {
		t.awaitIngressIPStatusAllocated(ctx, globalIngressIPName)
		allocatedIP := t.getGlobalIngressIPStatus(ctx, globalIngressIPName).AllocatedIP
		Expect(allocatedIP).ToNot(BeEmpty())

		internalSvcName := controllers.GetInternalSvcName(serviceName)
		intSvc := t.awaitService(ctx, internalSvcName)
		externalIP := intSvc.Spec.ExternalIPs[0]
		Expect(externalIP).To(Equal(allocatedIP))
		Expect(intSvc.Spec.Ports).To(Equal(service.Spec.Ports))
		Expect(intSvc.Spec.IPFamilyPolicy).ToNot(BeNil())
		Expect(*intSvc.Spec.IPFamilyPolicy).To(Equal(corev1.IPFamilyPolicySingleStack))
		Expect(intSvc.Spec.PublishNotReadyAddresses).To(BeFalse())

		finalizer := intSvc.GetFinalizers()[0]
		Expect(finalizer).To(Equal(controllers.InternalServiceFinalizer))
	})

	Context("and the service has PublishNotReadyAddresses set to true", func() {
		BeforeEach(func() {
			service.Spec.PublishNotReadyAddresses = true
		})

		It("should set PublishNotReadyAddresses to true on the internal submariner service", func(ctx context.Context) {
			intSvc := t.awaitService(ctx, controllers.GetInternalSvcName(serviceName))
			Expect(intSvc.Spec.PublishNotReadyAddresses).To(BeTrue())
		})
	})

	Context("with the IP pool exhausted", func() {
		BeforeEach(func() {
			_, err := t.pool.Allocate(t.pool.Size())
			Expect(err).To(Succeed())
		})

		It("should add an appropriate Status condition", func(ctx context.Context) {
			t.awaitStatusConditions(ctx, t.globalIngressIPs, globalIngressIPName, metav1.Condition{
				Type:   string(submarinerv1.GlobalEgressIPAllocated),
				Status: metav1.ConditionFalse,
				Reason: string(submarinerv1.IPPoolAllocationFailed),
			})
		})
	})

	Context("and retrieval of the service initially fails", func() {
		BeforeEach(func() {
			fake.FailOnAction(&t.dynClient.Fake, "services", "get", nil, true)
		})

		It("should eventually create the internal submariner service with an allocated global IP", func(ctx context.Context) {
			t.awaitIngressIPStatusAllocated(ctx, globalIngressIPName)
			allocatedIP := t.getGlobalIngressIPStatus(ctx, globalIngressIPName).AllocatedIP

			intSvc := t.awaitService(ctx, controllers.GetInternalSvcName(serviceName))
			Expect(intSvc.Spec.ExternalIPs).To(Equal([]string{allocatedIP}))
		})
	})

	Context("and then removed", func() {
		var allocatedIP string

		JustBeforeEach(func(ctx context.Context) {
			t.awaitIngressIPStatusAllocated(ctx, globalIngressIPName)
			allocatedIP = t.getGlobalIngressIPStatus(ctx, globalIngressIPName).AllocatedIP

			Expect(t.globalIngressIPs.Delete(ctx, globalIngressIPName, metav1.DeleteOptions{})).To(Succeed())
		})

		It("should release the allocated global IP", func() {
			t.awaitIPsReleasedFromPool(allocatedIP)
		})

		It("should delete the internal service", func(ctx context.Context) {
			internalSvcName := controllers.GetInternalSvcName(serviceName)
			t.awaitNoService(ctx, internalSvcName)
		})
	})
}

func testGlobalIngressIPCreatedHeadlessSvc(t *globalIngressIPControllerTestDriver, ingressIP *submarinerv1.GlobalIngressIP,
	awaitPacketFilterRules, awaitNoPacketFilterRules func(string), ruleMatch string,
) {
	JustBeforeEach(func(ctx context.Context) {
		service := newClusterIPService()
		t.createService(ctx, service)
		t.createGlobalIngressIP(ctx, ingressIP)
	})

	It("should successfully allocate a global IP", func(ctx context.Context) {
		t.awaitIngressIPStatusAllocated(ctx, globalIngressIPName)
		allocatedIP := t.getGlobalIngressIPStatus(ctx, globalIngressIPName).AllocatedIP
		Expect(allocatedIP).ToNot(BeEmpty())
		awaitPacketFilterRules(allocatedIP)
	})

	Context("with the IP pool exhausted", func() {
		BeforeEach(func() {
			_, err := t.pool.Allocate(t.pool.Size())
			Expect(err).To(Succeed())
		})

		It("should add an appropriate Status condition", func(ctx context.Context) {
			t.awaitStatusConditions(ctx, t.globalIngressIPs, globalIngressIPName, metav1.Condition{
				Type:   string(submarinerv1.GlobalEgressIPAllocated),
				Status: metav1.ConditionFalse,
				Reason: string(submarinerv1.IPPoolAllocationFailed),
			})
		})
	})

	Context("and programming of IP tables initially fails", func() {
		BeforeEach(func() {
			t.pFilter.AddFailOnAppendRuleMatcher(ContainSubstring(ruleMatch))
		})

		It("should eventually allocate a global IP", func(ctx context.Context) {
			t.awaitStatusConditions(ctx, t.globalIngressIPs, globalIngressIPName, metav1.Condition{
				Type:   string(submarinerv1.GlobalEgressIPAllocated),
				Status: metav1.ConditionFalse,
				Reason: string(submarinerv1.ProgramIPTableRulesFailed),
			}, metav1.Condition{
				Type:   string(submarinerv1.GlobalEgressIPAllocated),
				Status: metav1.ConditionTrue,
			})

			awaitPacketFilterRules(t.getGlobalIngressIPStatus(ctx, globalIngressIPName).AllocatedIP)
		})
	})

	Context("and then removed", func() {
		var allocatedIP string

		JustBeforeEach(func(ctx context.Context) {
			t.awaitIngressIPStatusAllocated(ctx, globalIngressIPName)
			allocatedIP = t.getGlobalIngressIPStatus(ctx, globalIngressIPName).AllocatedIP

			Expect(t.globalIngressIPs.Delete(ctx, globalIngressIPName, metav1.DeleteOptions{})).To(Succeed())
		})

		It("should release the allocated global IP", func() {
			t.awaitIPsReleasedFromPool(allocatedIP)
			awaitNoPacketFilterRules(allocatedIP)
		})

		Context("and cleanup of IP tables initially fails", func() {
			BeforeEach(func() {
				t.pFilter.AddFailOnDeleteRuleMatcher(ContainSubstring(ruleMatch))
			})

			It("should eventually cleanup the IP tables and reallocate", func() {
				t.awaitIPsReleasedFromPool(allocatedIP)
				awaitNoPacketFilterRules(allocatedIP)
			})
		})
	})
}

func testExistingGlobalIngressIPClusterIPSvc(t *globalIngressIPControllerTestDriver, ingressIP *submarinerv1.GlobalIngressIP) {
	var existing *submarinerv1.GlobalIngressIP

	BeforeEach(func() {
		existing = ingressIP.DeepCopy()
	})

	Context("with an allocated IP", func() {
		BeforeEach(func(ctx context.Context) {
			existing.Status.AllocatedIP = globalIP1
			exportedService := newClusterIPService()
			t.createService(ctx, exportedService)

			internalSvc := newGlobalnetInternalService(controllers.GetInternalSvcName(serviceName))
			internalSvc.Spec.ExternalIPs = []string{existing.Status.AllocatedIP}
			t.createService(ctx, internalSvc)
			t.createGlobalIngressIP(ctx, existing)
		})

		It("should not reallocate the global IP", func(ctx context.Context) {
			Consistently(func() string {
				return t.getGlobalIngressIPStatus(ctx, existing.Name).AllocatedIP
			}, 200*time.Millisecond).Should(Equal(existing.Status.AllocatedIP))
		})

		It("should not update the Status conditions", func(ctx context.Context) {
			Consistently(func() int {
				return len(t.getGlobalIngressIPStatus(ctx, existing.Name).Conditions)
			}, 200*time.Millisecond).Should(Equal(0))
		})

		It("should reserve the previously allocated IP", func(ctx context.Context) {
			t.verifyIPsReservedInPool(t.getGlobalIngressIPStatus(ctx, existing.Name).AllocatedIP)
		})

		Context("and it's already reserved", func() {
			BeforeEach(func() {
				Expect(t.pool.Reserve(existing.Status.AllocatedIP)).To(Succeed())
			})

			It("should reallocate the global IP", func(ctx context.Context) {
				t.awaitIngressIPStatus(ctx, globalIngressIPName, metav1.Condition{
					Type:   string(submarinerv1.GlobalEgressIPAllocated),
					Status: metav1.ConditionFalse,
					Reason: "ReserveAllocatedIPsFailed",
				}, metav1.Condition{
					Type:   string(submarinerv1.GlobalEgressIPAllocated),
					Status: metav1.ConditionTrue,
				})
			})
		})

		Context("and retrieval of the internal service fails", func() {
			BeforeEach(func() {
				t.expectInstantiationError = true
				fake.FailOnAction(&t.dynClient.Fake, "services", "get", nil, true)
			})

			It("should return an error on instantiation and not reallocate the global IP", func(ctx context.Context) {
				Consistently(func() string {
					return t.getGlobalIngressIPStatus(ctx, existing.Name).AllocatedIP
				}, 200*time.Millisecond).Should(Equal(existing.Status.AllocatedIP))

				t.verifyIPsReservedInPool(existing.Status.AllocatedIP)
			})
		})
	})

	Context("with an allocated IP but missing internal service", func() {
		BeforeEach(func(ctx context.Context) {
			existing.Status.AllocatedIP = globalIP1
			exportedService := newClusterIPService()
			t.createService(ctx, exportedService)
			t.createGlobalIngressIP(ctx, existing)
		})

		It("should create the internal service and not reallocate the global IP", func(ctx context.Context) {
			internalSvcName := controllers.GetInternalSvcName(serviceName)
			intSvc := t.awaitService(ctx, internalSvcName)
			Expect(intSvc.Spec.ExternalIPs).To(HaveExactElements(existing.Status.AllocatedIP))

			status := t.getGlobalIngressIPStatus(ctx, existing.Name)
			Expect(status.AllocatedIP).To(Equal(existing.Status.AllocatedIP))

			t.verifyIPsReservedInPool(existing.Status.AllocatedIP)
		})
	})

	Context("and external IP of the internal service does not match the allocated global IP", func() {
		BeforeEach(func(ctx context.Context) {
			existing.Status.AllocatedIP = globalIP1
			exportedService := newClusterIPService()
			t.createService(ctx, exportedService)

			internalSvc := newGlobalnetInternalService(controllers.GetInternalSvcName(serviceName))
			internalSvc.Spec.ExternalIPs = []string{globalIP2}
			t.createService(ctx, internalSvc)
			t.createGlobalIngressIP(ctx, existing)
		})

		It("should recreate the internal service with the allocated global IP", func(ctx context.Context) {
			Eventually(ctx, func(ctx context.Context) []string {
				return t.awaitService(ctx, controllers.GetInternalSvcName(serviceName)).Spec.ExternalIPs
			}).Should(HaveExactElements(existing.Status.AllocatedIP))

			Consistently(func() string {
				return t.getGlobalIngressIPStatus(ctx, existing.Name).AllocatedIP
			}, 200*time.Millisecond).Should(Equal(existing.Status.AllocatedIP))
		})
	})

	Context("without an allocated IP", func() {
		BeforeEach(func(ctx context.Context) {
			service := newClusterIPService()
			t.createService(ctx, service)
			t.createGlobalIngressIP(ctx, existing)
		})

		It("should allocate it", func(ctx context.Context) {
			t.awaitIngressIPStatusAllocated(ctx, globalIngressIPName)
			allocatedIP := t.getGlobalIngressIPStatus(ctx, globalIngressIPName).AllocatedIP
			Expect(allocatedIP).ToNot(BeEmpty())
		})

		It("should create an internal submariner service", func(ctx context.Context) {
			internalSvcName := controllers.GetInternalSvcName(serviceName)
			intSvc := t.awaitService(ctx, internalSvcName)
			externalIP := intSvc.Spec.ExternalIPs[0]
			Expect(externalIP).ToNot(BeEmpty())
		})
	})

	Context("with previously appended Status conditions", func() {
		BeforeEach(func(ctx context.Context) {
			existing.Status.Conditions = []metav1.Condition{
				{
					Type:    string(submarinerv1.GlobalEgressIPAllocated),
					Status:  metav1.ConditionFalse,
					Reason:  "AppendedCondition1",
					Message: "Should be removed",
				},
				{
					Type:    string(submarinerv1.GlobalEgressIPAllocated),
					Status:  metav1.ConditionTrue,
					Reason:  metav1.StatusSuccess,
					Message: "Allocated global IPs",
				},
			}

			t.createGlobalIngressIP(ctx, existing)
		})

		It("should trim the Status conditions", func(ctx context.Context) {
			t.awaitStatusConditions(ctx, t.globalIngressIPs, existing.Name, metav1.Condition{
				Type:   string(submarinerv1.GlobalEgressIPAllocated),
				Status: metav1.ConditionTrue,
			})
		})
	})
}

func testExistingGlobalIngressIPHeadlessSvc(t *globalIngressIPControllerTestDriver, ingressIP *submarinerv1.GlobalIngressIP,
	awaitPacketFilterRules func(string),
) {
	var existing *submarinerv1.GlobalIngressIP

	BeforeEach(func() {
		existing = ingressIP.DeepCopy()
	})

	Context("with an allocated IP", func() {
		BeforeEach(func(ctx context.Context) {
			existing.Status.AllocatedIP = globalIP1
			t.createGlobalIngressIP(ctx, existing)
		})

		It("should not reallocate the global IP", func(ctx context.Context) {
			Consistently(func() string {
				return t.getGlobalIngressIPStatus(ctx, existing.Name).AllocatedIP
			}, 200*time.Millisecond).Should(Equal(existing.Status.AllocatedIP))
		})

		It("should not update the Status conditions", func(ctx context.Context) {
			Consistently(func() int {
				return len(t.getGlobalIngressIPStatus(ctx, existing.Name).Conditions)
			}, 200*time.Millisecond).Should(Equal(0))
		})

		It("should reserve the previously allocated IP", func(ctx context.Context) {
			t.verifyIPsReservedInPool(t.getGlobalIngressIPStatus(ctx, existing.Name).AllocatedIP)
		})

		It("should program the relevant IP table rules", func() {
			awaitPacketFilterRules(existing.Status.AllocatedIP)
		})

		Context("and it's already reserved", func() {
			BeforeEach(func() {
				Expect(t.pool.Reserve(existing.Status.AllocatedIP)).To(Succeed())
			})

			It("should reallocate the global IP", func(ctx context.Context) {
				t.awaitIngressIPStatus(ctx, globalIngressIPName, metav1.Condition{
					Type:   string(submarinerv1.GlobalEgressIPAllocated),
					Status: metav1.ConditionFalse,
					Reason: "ReserveAllocatedIPsFailed",
				}, metav1.Condition{
					Type:   string(submarinerv1.GlobalEgressIPAllocated),
					Status: metav1.ConditionTrue,
				})

				awaitPacketFilterRules(t.getGlobalIngressIPStatus(ctx, globalIngressIPName).AllocatedIP)
			})
		})

		Context("and programming the IP table rules fails", func() {
			BeforeEach(func() {
				t.expectInstantiationError = true
				t.pFilter.AddFailOnAppendRuleMatcher(ContainSubstring(existing.Status.AllocatedIP))
			})

			It("should return an error on instantiation and not reallocate the global IPs", func(ctx context.Context) {
				Consistently(func() string {
					return t.getGlobalIngressIPStatus(ctx, existing.Name).AllocatedIP
				}, 200*time.Millisecond).Should(Equal(existing.Status.AllocatedIP))
			})
		})
	})

	Context("without an allocated IP", func() {
		BeforeEach(func(ctx context.Context) {
			t.createGlobalIngressIP(ctx, existing)
		})

		It("should allocate it and program the relevant IP table rules", func(ctx context.Context) {
			t.awaitIngressIPStatusAllocated(ctx, globalIngressIPName)
			awaitPacketFilterRules(existing.Status.AllocatedIP)
		})
	})
}

type globalIngressIPControllerTestDriver struct {
	*testDriverBase
}

func newGlobalIngressIPControllerDriver() *globalIngressIPControllerTestDriver {
	t := &globalIngressIPControllerTestDriver{}

	BeforeEach(func() {
		t.testDriverBase = newTestDriverBase()
		t.testDriverBase.initChains()

		var err error

		t.pool, err = ipam.NewIPPool(t.globalCIDR, metrics.GlobalnetMetricsReporter)
		Expect(err).To(Succeed())
	})

	JustBeforeEach(func(ctx context.Context) {
		t.start(ctx)
	})

	AfterEach(func(ctx context.Context) {
		t.testDriverBase.afterEach(ctx)
	})

	return t
}

func (t *globalIngressIPControllerTestDriver) start(ctx context.Context) syncer.Interface {
	controller, err := controllers.NewGlobalIngressIPController(ctx, &syncer.ResourceSyncerConfig{
		SourceClient: t.dynClient,
		RestMapper:   t.restMapper,
		Scheme:       t.scheme,
	}, t.pool)

	if t.expectInstantiationError {
		Expect(err).To(HaveOccurred())
		return nil
	}

	Expect(err).To(Succeed())

	t.controller = controller

	Expect(t.controller.Start(ctx)).To(Succeed())

	testutil.AwaitWatchAction(&t.dynClient.Fake, "globalingressips")

	return controller.GetSyncer()
}

func (t *globalIngressIPControllerTestDriver) awaitPodEgressRules(podIP, snatIP string) {
	t.pFilter.AwaitRule(packetfilter.TableTypeNAT, chains.SmGlobalnetEgressForHeadlessSvcPods, And(ContainSubstring(podIP),
		ContainSubstring(snatIP)))
}

func (t *globalIngressIPControllerTestDriver) awaitNoPodEgressRules(podIP, snatIP string) {
	t.pFilter.AwaitNoRule(packetfilter.TableTypeNAT, chains.SmGlobalnetEgressForHeadlessSvcPods, Or(ContainSubstring(podIP),
		ContainSubstring(snatIP)))
}

func (t *globalIngressIPControllerTestDriver) awaitPodIngressRules(podIP, snatIP string) {
	t.pFilter.AwaitRule(packetfilter.TableTypeNAT, chains.SmGlobalnetIngress, And(ContainSubstring(podIP), ContainSubstring(snatIP)))
}

func (t *globalIngressIPControllerTestDriver) awaitNoPodIngressRules(podIP, snatIP string) {
	t.pFilter.AwaitNoRule(packetfilter.TableTypeNAT, chains.SmGlobalnetIngress, Or(ContainSubstring(podIP), ContainSubstring(snatIP)))
}

func (t *globalIngressIPControllerTestDriver) awaitEndpointsEgressRules(endpointsIP, snatIP string) {
	t.pFilter.AwaitRule(packetfilter.TableTypeNAT,
		chains.SmGlobalnetEgressForHeadlessSvcEPs, And(ContainSubstring(endpointsIP), ContainSubstring(snatIP)))
}

func (t *globalIngressIPControllerTestDriver) awaitNoEndpointsEgressRules(endpointsIP, snatIP string) {
	t.pFilter.AwaitNoRule(packetfilter.TableTypeNAT,
		chains.SmGlobalnetEgressForHeadlessSvcEPs, Or(ContainSubstring(endpointsIP), ContainSubstring(snatIP)))
}

func (t *globalIngressIPControllerTestDriver) awaitEndpointsIngressRules(endpointsIP, snatIP string) {
	t.pFilter.AwaitRule(packetfilter.TableTypeNAT, chains.SmGlobalnetIngress, And(ContainSubstring(endpointsIP), ContainSubstring(snatIP)))
}

func (t *globalIngressIPControllerTestDriver) awaitNoEndpointsIngressRules(endpointsIP, snatIP string) {
	t.pFilter.AwaitNoRule(packetfilter.TableTypeNAT, chains.SmGlobalnetIngress, Or(ContainSubstring(endpointsIP), ContainSubstring(snatIP)))
}
