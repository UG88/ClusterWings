package config

// KubernetesConfiguration defines the configuration settings for the Kubernetes runtime driver.
type KubernetesConfiguration struct {
	// Kubeconfig is the path to the kubeconfig file. If empty, in-cluster configuration will be used.
	Kubeconfig string `default:"" json:"kubeconfig" yaml:"kubeconfig"`

	// Namespace is the target Kubernetes namespace for running game server pods and resources.
	Namespace string `default:"pterodactyl" json:"namespace" yaml:"namespace"`

	// StorageClass specifies the Kubernetes StorageClass to use when creating PVCs.
	// If empty, the cluster's default StorageClass is used.
	StorageClass string `default:"" json:"storage_class" yaml:"storage_class"`

	// ServiceType specifies the service expose mode ("NodePort", "ClusterIP", "LoadBalancer", "HostPort").
	ServiceType string `default:"NodePort" json:"service_type" yaml:"service_type"`

	// NodeName locks Pod scheduling to a specific node name. If empty, standard scheduler is used.
	NodeName string `default:"" json:"node_name" yaml:"node_name"`
}
