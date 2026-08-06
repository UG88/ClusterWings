package kubernetes

import (
	"path/filepath"
	"sync"

	"emperror.dev/errors"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/util/homedir"

	"github.com/pterodactyl/wings/config"
)

var (
	_onceClient sync.Once
	_client     *kubernetes.Clientset
	_restConfig *rest.Config
	_clientErr  error
)

// Client returns the shared Kubernetes clientset and REST config.
func Client() (*kubernetes.Clientset, *rest.Config, error) {
	_onceClient.Do(func() {
		cfg := config.Get().Kubernetes
		var restCfg *rest.Config
		var err error

		if cfg.Kubeconfig != "" {
			restCfg, err = clientcmd.BuildConfigFromFlags("", cfg.Kubeconfig)
		} else {
			// Try in-cluster config first
			restCfg, err = rest.InClusterConfig()
			if err != nil {
				// Fallback to home dir ~/.kube/config
				home := homedir.HomeDir()
				if home != "" {
					kubeconfig := filepath.Join(home, ".kube", "config")
					restCfg, err = clientcmd.BuildConfigFromFlags("", kubeconfig)
				}
			}
		}

		if err != nil {
			_clientErr = errors.Wrap(err, "kubernetes: failed to create kubeconfig rest config")
			return
		}

		clientset, kerr := kubernetes.NewForConfig(restCfg)
		if kerr != nil {
			_clientErr = errors.Wrap(kerr, "kubernetes: failed to create clientset")
			return
		}

		_restConfig = restCfg
		_client = clientset
	})

	return _client, _restConfig, _clientErr
}
