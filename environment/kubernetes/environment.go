package kubernetes

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"emperror.dev/errors"
	"github.com/apex/log"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/remotecommand"

	"github.com/pterodactyl/wings/config"
	"github.com/pterodactyl/wings/environment"
	"github.com/pterodactyl/wings/events"
	"github.com/pterodactyl/wings/remote"
	"github.com/pterodactyl/wings/system"
)

// Ensure that the Kubernetes environment implements ProcessEnvironment interface.
var _ environment.ProcessEnvironment = (*Environment)(nil)

type Environment struct {
	mu sync.RWMutex

	// Server UUID identifier
	Id string

	Configuration *environment.Configuration
	meta          *Metadata

	client     *kubernetes.Clientset
	restConfig *rest.Config

	emitter       *events.Bus
	logCallbackMx sync.Mutex
	logCallback   func([]byte)

	st *system.AtomicString

	execStdin  io.WriteCloser
	attached   atomic.Bool
	cancelLogs context.CancelFunc
}

// New creates a new Kubernetes server environment.
func New(id string, m *Metadata, c *environment.Configuration) (*Environment, error) {
	cli, restCfg, err := Client()
	if err != nil {
		return nil, err
	}

	e := &Environment{
		Id:            id,
		Configuration: c,
		meta:          m,
		client:        cli,
		restConfig:    restCfg,
		st:            system.NewAtomicString(environment.ProcessOfflineState),
		emitter:       events.NewBus(),
	}

	return e, nil
}

func (e *Environment) log() *log.Entry {
	return log.WithField("environment", e.Type()).WithField("server_id", e.Id)
}

func (e *Environment) Type() string {
	return "kubernetes"
}

func (e *Environment) podName() string {
	return "pterodactyl-" + e.Id
}

func (e *Environment) pvcName() string {
	return "pterodactyl-pvc-" + e.Id
}

func (e *Environment) serviceName() string {
	return "pterodactyl-svc-" + e.Id
}

func (e *Environment) configMapName() string {
	return "pterodactyl-cm-" + e.Id
}

func (e *Environment) namespace() string {
	ns := config.Get().Kubernetes.Namespace
	if ns == "" {
		return "pterodactyl"
	}
	return ns
}

func (e *Environment) Config() *environment.Configuration {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.Configuration
}

func (e *Environment) Events() *events.Bus {
	return e.emitter
}

func (e *Environment) State() string {
	return e.st.Load()
}

func (e *Environment) SetState(state string) {
	if state != environment.ProcessOfflineState &&
		state != environment.ProcessStartingState &&
		state != environment.ProcessRunningState &&
		state != environment.ProcessStoppingState {
		panic(errors.Errorf("invalid server state received: %s", state))
	}

	if e.State() != state {
		e.st.Store(state)
		e.Events().Publish(environment.StateChangeEvent, state)
	}
}

func (e *Environment) SetLogCallback(f func([]byte)) {
	e.logCallbackMx.Lock()
	defer e.logCallbackMx.Unlock()
	e.logCallback = f
}

// Exists checks if the server's Pod exists in Kubernetes.
func (e *Environment) Exists() (bool, error) {
	ctx := context.Background()
	_, err := e.client.CoreV1().Pods(e.namespace()).Get(ctx, e.podName(), metav1.GetOptions{})
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return false, err
		}
		// Check if error is NotFound
		if strings.Contains(err.Error(), "not found") {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// IsRunning checks if the server's Pod is in Running phase.
func (e *Environment) IsRunning(ctx context.Context) (bool, error) {
	pod, err := e.client.CoreV1().Pods(e.namespace()).Get(ctx, e.podName(), metav1.GetOptions{})
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			return false, nil
		}
		return false, err
	}
	return pod.Status.Phase == corev1.PodRunning, nil
}

func (e *Environment) ExitState() (uint32, bool, error) {
	ctx := context.Background()
	pod, err := e.client.CoreV1().Pods(e.namespace()).Get(ctx, e.podName(), metav1.GetOptions{})
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			return 0, false, nil
		}
		return 0, false, err
	}

	for _, cs := range pod.Status.ContainerStatuses {
		if cs.Name == "server" && cs.State.Terminated != nil {
			oom := cs.State.Terminated.Reason == "OOMKilled"
			return uint32(cs.State.Terminated.ExitCode), oom, nil
		}
	}
	return 0, false, nil
}

// ensureNamespace creates the target namespace if it does not already exist.
func (e *Environment) ensureNamespace(ctx context.Context) error {
	nsName := e.namespace()
	_, err := e.client.CoreV1().Namespaces().Get(ctx, nsName, metav1.GetOptions{})
	if err == nil {
		return nil
	}

	ns := &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: nsName,
			Labels: map[string]string{
				"app.kubernetes.io/managed-by": "wings",
			},
		},
	}
	_, err = e.client.CoreV1().Namespaces().Create(ctx, ns, metav1.CreateOptions{})
	if err != nil && !strings.Contains(err.Error(), "already exists") {
		return errors.Wrap(err, "kubernetes: failed to create namespace")
	}
	return nil
}

// Create generates PVC, ConfigMap, Service, and Pod resources for the game server.
func (e *Environment) Create() error {
	ctx := context.Background()
	if err := e.ensureNamespace(ctx); err != nil {
		return err
	}

	cfg := config.Get()
	labels := map[string]string{
		"app.kubernetes.io/managed-by": "wings",
		"pterodactyl.io/server-id":    e.Id,
		"Service":                     "Pterodactyl",
		"ContainerType":               "server_process",
	}

	// 1. ConfigMap for environment variables
	cmData := make(map[string]string)
	for _, envStr := range e.Configuration.EnvironmentVariables() {
		parts := strings.SplitN(envStr, "=", 2)
		if len(parts) == 2 {
			cmData[parts[0]] = parts[1]
		}
	}

	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      e.configMapName(),
			Namespace: e.namespace(),
			Labels:    labels,
		},
		Data: cmData,
	}

	_, err := e.client.CoreV1().ConfigMaps(e.namespace()).Create(ctx, cm, metav1.CreateOptions{})
	if err != nil && !strings.Contains(err.Error(), "already exists") {
		_, _ = e.client.CoreV1().ConfigMaps(e.namespace()).Update(ctx, cm, metav1.UpdateOptions{})
	}

	// 2. PVC for server data persistence
	pvc := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{
			Name:      e.pvcName(),
			Namespace: e.namespace(),
			Labels:    labels,
		},
		Spec: corev1.PersistentVolumeClaimSpec{
			AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
			Resources: corev1.VolumeResourceRequirements{
				Requests: corev1.ResourceList{
					corev1.ResourceStorage: resource.MustParse("10Gi"),
				},
			},
		},
	}
	if cfg.Kubernetes.StorageClass != "" {
		sc := cfg.Kubernetes.StorageClass
		pvc.Spec.StorageClassName = &sc
	}

	_, err = e.client.CoreV1().PersistentVolumeClaims(e.namespace()).Create(ctx, pvc, metav1.CreateOptions{})
	if err != nil && !strings.Contains(err.Error(), "already exists") {
		e.log().WithField("error", err).Debug("pvc creation notice")
	}

	// 3. Service for network port bindings
	var ports []corev1.ServicePort
	allocs := e.Configuration.Allocations()
	for portStr, bindings := range allocs.DockerBindings() {
		portInt, _ := strconv.Atoi(strings.Split(portStr, "/")[0])
		proto := corev1.ProtocolTCP
		if strings.HasSuffix(portStr, "/udp") {
			proto = corev1.ProtocolUDP
		}

		for _, binding := range bindings {
			hostPortInt, _ := strconv.Atoi(binding.HostPort)
			ports = append(ports, corev1.ServicePort{
				Name:       fmt.Sprintf("port-%d", hostPortInt),
				Port:       int32(hostPortInt),
				TargetPort: intstr.FromInt(portInt),
				Protocol:   proto,
			})
		}
	}

	svcType := corev1.ServiceTypeNodePort
	if cfg.Kubernetes.ServiceType == "ClusterIP" {
		svcType = corev1.ServiceTypeClusterIP
	} else if cfg.Kubernetes.ServiceType == "LoadBalancer" {
		svcType = corev1.ServiceTypeLoadBalancer
	}

	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      e.serviceName(),
			Namespace: e.namespace(),
			Labels:    labels,
		},
		Spec: corev1.ServiceSpec{
			Type:     svcType,
			Selector: labels,
			Ports:    ports,
		},
	}

	if len(ports) > 0 {
		_, err = e.client.CoreV1().Services(e.namespace()).Create(ctx, svc, metav1.CreateOptions{})
		if err != nil && !strings.Contains(err.Error(), "already exists") {
			e.log().WithField("error", err).Debug("service creation notice")
		}
	}

	// 4. Pod Spec
	lim := e.Configuration.Limits()
	memLimitBytes := lim.MemoryLimit * 1024 * 1024
	cpuLimitMillis := lim.CpuLimit * 10

	reqResources := corev1.ResourceList{}
	limitResources := corev1.ResourceList{}

	if memLimitBytes > 0 {
		limitResources[corev1.ResourceMemory] = *resource.NewQuantity(memLimitBytes, resource.BinarySI)
		reqResources[corev1.ResourceMemory] = *resource.NewQuantity(memLimitBytes/2, resource.BinarySI)
	}
	if cpuLimitMillis > 0 {
		limitResources[corev1.ResourceCPU] = *resource.NewMilliQuantity(cpuLimitMillis, resource.DecimalSI)
		reqResources[corev1.ResourceCPU] = *resource.NewMilliQuantity(cpuLimitMillis/2, resource.DecimalSI)
	}

	img := strings.TrimPrefix(e.meta.Image, "~")

	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      e.podName(),
			Namespace: e.namespace(),
			Labels:    labels,
		},
		Spec: corev1.PodSpec{
			RestartPolicy: corev1.RestartPolicyNever,
			NodeName:      cfg.Kubernetes.NodeName,
			Containers: []corev1.Container{
				{
					Name:            "server",
					Image:           img,
					ImagePullPolicy: corev1.PullIfNotPresent,
					TTY:             true,
					Stdin:           true,
					StdinOnce:       false,
					EnvFrom: []corev1.EnvFromSource{
						{
							ConfigMapRef: &corev1.ConfigMapEnvSource{
								LocalObjectReference: corev1.LocalObjectReference{
									Name: e.configMapName(),
								},
							},
						},
					},
					Resources: corev1.ResourceRequirements{
						Requests: reqResources,
						Limits:   limitResources,
					},
					VolumeMounts: []corev1.VolumeMount{
						{
							Name:      "data",
							MountPath: "/home/container",
						},
					},
				},
			},
			Volumes: []corev1.Volume{
				{
					Name: "data",
					VolumeSource: corev1.VolumeSource{
						PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{
							ClaimName: e.pvcName(),
						},
					},
				},
			},
		},
	}

	_, err = e.client.CoreV1().Pods(e.namespace()).Create(ctx, pod, metav1.CreateOptions{})
	if err != nil && !strings.Contains(err.Error(), "already exists") {
		return errors.Wrap(err, "kubernetes: failed to create pod")
	}

	return nil
}

func (e *Environment) OnBeforeStart(ctx context.Context) error {
	// Recreate pod if it already exists to pick up new configurations
	_ = e.client.CoreV1().Pods(e.namespace()).Delete(ctx, e.podName(), metav1.DeleteOptions{})
	return e.Create()
}

func (e *Environment) Start(ctx context.Context) error {
	e.SetState(environment.ProcessStartingState)

	if err := e.OnBeforeStart(ctx); err != nil {
		e.SetState(environment.ProcessOfflineState)
		return errors.Wrap(err, "kubernetes: pre-boot failed")
	}

	// Wait for pod to reach Running state
	watchCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-watchCtx.Done():
			e.SetState(environment.ProcessOfflineState)
			return errors.New("kubernetes: timed out waiting for pod to start")
		case <-ticker.C:
			running, err := e.IsRunning(ctx)
			if err != nil {
				continue
			}
			if running {
				e.SetState(environment.ProcessRunningState)
				return e.Attach(ctx)
			}
		}
	}
}

func (e *Environment) Attach(ctx context.Context) error {
	if e.attached.Load() {
		return nil
	}

	logCtx, cancel := context.WithCancel(context.Background())
	e.cancelLogs = cancel

	req := e.client.CoreV1().Pods(e.namespace()).GetLogs(e.podName(), &corev1.PodLogOptions{
		Follow:     true,
		TailLines:  ptrTo(int64(100)),
		Timestamps: false,
	})

	stream, err := req.Stream(logCtx)
	if err != nil {
		return errors.Wrap(err, "kubernetes: failed to open log stream")
	}

	e.attached.Store(true)

	go func() {
		defer stream.Close()
		defer func() {
			e.attached.Store(false)
			e.SetState(environment.ProcessOfflineState)
		}()

		_ = system.ScanReader(stream, func(v []byte) {
			e.logCallbackMx.Lock()
			defer e.logCallbackMx.Unlock()
			if e.logCallback != nil {
				e.logCallback(v)
			}
		})
	}()

	return nil
}

func (e *Environment) Stop(ctx context.Context) error {
	if e.State() != environment.ProcessOfflineState {
		e.SetState(environment.ProcessStoppingState)
	}

	s := e.meta.Stop
	if e.attached.Load() && s.Type == remote.ProcessStopCommand {
		return e.SendCommand(s.Value)
	}

	// Native Kubernetes pod deletion gracefully stops process
	grace := int64(30)
	err := e.client.CoreV1().Pods(e.namespace()).Delete(ctx, e.podName(), metav1.DeleteOptions{
		GracePeriodSeconds: &grace,
	})
	if err != nil && !strings.Contains(err.Error(), "not found") {
		return errors.Wrap(err, "kubernetes: failed to stop pod")
	}

	e.SetState(environment.ProcessOfflineState)
	return nil
}

func (e *Environment) WaitForStop(ctx context.Context, duration time.Duration, terminate bool) error {
	tctx, cancel := context.WithTimeout(ctx, duration)
	defer cancel()

	if err := e.Stop(tctx); err != nil {
		if terminate {
			return e.Terminate(ctx, "SIGKILL")
		}
		return err
	}

	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-tctx.Done():
			if terminate {
				return e.Terminate(ctx, "SIGKILL")
			}
			return tctx.Err()
		case <-ticker.C:
			running, _ := e.IsRunning(ctx)
			if !running {
				return nil
			}
		}
	}
}

func (e *Environment) Terminate(ctx context.Context, signal string) error {
	e.SetState(environment.ProcessStoppingState)

	grace := int64(0)
	err := e.client.CoreV1().Pods(e.namespace()).Delete(ctx, e.podName(), metav1.DeleteOptions{
		GracePeriodSeconds: &grace,
	})

	e.SetState(environment.ProcessOfflineState)

	if err != nil && !strings.Contains(err.Error(), "not found") {
		return errors.Wrap(err, "kubernetes: failed to terminate pod")
	}
	return nil
}

func (e *Environment) Destroy() error {
	ctx := context.Background()
	e.SetState(environment.ProcessStoppingState)

	_ = e.client.CoreV1().Pods(e.namespace()).Delete(ctx, e.podName(), metav1.DeleteOptions{})
	_ = e.client.CoreV1().Services(e.namespace()).Delete(ctx, e.serviceName(), metav1.DeleteOptions{})
	_ = e.client.CoreV1().ConfigMaps(e.namespace()).Delete(ctx, e.configMapName(), metav1.DeleteOptions{})
	_ = e.client.CoreV1().PersistentVolumeClaims(e.namespace()).Delete(ctx, e.pvcName(), metav1.DeleteOptions{})

	e.SetState(environment.ProcessOfflineState)
	return nil
}

func (e *Environment) SendCommand(c string) error {
	req := e.client.CoreV1().RESTClient().Post().
		Resource("pods").
		Name(e.podName()).
		Namespace(e.namespace()).
		SubResource("exec").
		VersionedParams(&corev1.PodExecOptions{
			Container: "server",
			Stdin:     true,
			Stdout:    true,
			Stderr:    true,
			TTY:       true,
			Command:   []string{"/bin/sh", "-c", c + "\n"},
		}, scheme.ParameterCodec)

	exec, err := remotecommand.NewSPDYExecutor(e.restConfig, "POST", req.URL())
	if err != nil {
		return errors.Wrap(err, "kubernetes: failed to create spdy exec")
	}

	err = exec.Stream(remotecommand.StreamOptions{
		Stdin:  strings.NewReader(c + "\n"),
		Stdout: io.Discard,
		Stderr: io.Discard,
		Tty:    true,
	})

	return errors.Wrap(err, "kubernetes: failed to execute command in pod")
}

func (e *Environment) Readlog(lines int) ([]string, error) {
	ctx := context.Background()
	req := e.client.CoreV1().Pods(e.namespace()).GetLogs(e.podName(), &corev1.PodLogOptions{
		TailLines: ptrTo(int64(lines)),
	})

	r, err := req.Stream(ctx)
	if err != nil {
		return nil, errors.Wrap(err, "kubernetes: failed to fetch pod logs")
	}
	defer r.Close()

	var logs []string
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		logs = append(logs, scanner.Text())
	}
	return logs, nil
}

func (e *Environment) InSituUpdate() error {
	// Kubernetes pod resources are updated on recreate
	return nil
}

func (e *Environment) Uptime(ctx context.Context) (int64, error) {
	pod, err := e.client.CoreV1().Pods(e.namespace()).Get(ctx, e.podName(), metav1.GetOptions{})
	if err != nil {
		return 0, nil
	}
	if pod.Status.StartTime == nil {
		return 0, nil
	}
	return time.Since(pod.Status.StartTime.Time).Milliseconds(), nil
}

func ptrTo[T any](v T) *T {
	return &v
}
