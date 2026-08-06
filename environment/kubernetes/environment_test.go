package kubernetes

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/pterodactyl/wings/config"
	"github.com/pterodactyl/wings/environment"
)

func TestKubernetesEnvironmentTypes(t *testing.T) {
	meta := &Metadata{
		Image: "quay.io/pterodactyl/core:java",
	}

	cfg := &environment.Configuration{}
	env := &Environment{
		Id:            "test-server-123",
		Configuration: cfg,
		meta:          meta,
	}

	assert.Equal(t, "kubernetes", env.Type())
	assert.Equal(t, "pterodactyl-test-server-123", env.podName())
	assert.Equal(t, "pterodactyl-pvc-test-server-123", env.pvcName())
	assert.Equal(t, "pterodactyl-svc-test-server-123", env.serviceName())
	assert.Equal(t, "pterodactyl-cm-test-server-123", env.configMapName())
}

func TestFactorySelector(t *testing.T) {
	config.Update(func(c *config.Configuration) {
		c.ContainerRuntime = "kubernetes"
	})

	assert.Equal(t, "kubernetes", config.Get().ContainerRuntime)
}
