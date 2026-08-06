package environment

import (
	"context"

	"github.com/pterodactyl/wings/environment/kubernetes"
)

// New creates a new Kubernetes ProcessEnvironment.
func New(id string, image string, envCfg *Configuration) (ProcessEnvironment, error) {
	meta := &kubernetes.Metadata{
		Image: image,
	}
	return kubernetes.New(id, meta, envCfg)
}

// ConfigureRuntime initializes the Kubernetes client-go connection.
func ConfigureRuntime(ctx context.Context) error {
	_, _, err := kubernetes.Client()
	return err
}
