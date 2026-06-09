package homeassistant

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/crazy-max/diun/v4/internal/model"
	"github.com/crazy-max/diun/v4/internal/notif/notifier"
	"github.com/crazy-max/diun/v4/internal/secret"
	MQTT "github.com/eclipse/paho.mqtt.golang"
)

// Client represents an active mqtt notification object
type Client struct {
	*notifier.Notifier
	cfg        *model.NotifHomeAssistant
	meta       model.Meta
	mqttClient MQTT.Client
}

// New creates a new mqtt notification instance
func New(config *model.NotifHomeAssistant, meta model.Meta) notifier.Notifier {
	return notifier.Notifier{
		Handler: &Client{
			cfg:  config,
			meta: meta,
		},
	}
}

// Name returns notifier's name
func (c *Client) Name() string {
	return "homeassistant"
}

func getLast8Chars(digest string) string {
	if len(digest) >= 8 {
		return digest[len(digest)-8:]
	}
	return digest
}

// Send creates and sends a mqtt notification with an entry
func (c *Client) Send(entry model.NotifEntry) error {
	username, err := secret.GetSecret(c.cfg.Username, c.cfg.UsernameFile)
	if err != nil {
		return err
	}

	password, err := secret.GetSecret(c.cfg.Password, c.cfg.PasswordFile)
	if err != nil {
		return err
	}

	// Extract the image string
	imageStr := entry.Image.String()
	// Extract the repository name (without version) and sanitize it
	repoName := strings.Split(strings.Split(imageStr, ":")[0], "@")[0]
	parts := strings.Split(repoName, "/")
	extractedName := parts[len(parts)-1]
	re := regexp.MustCompile(`[^a-zA-Z0-9_-]`)
	sanitizedImage := re.ReplaceAllString(repoName, "-")

	// Define the topics
	availabilityTopic := fmt.Sprintf("%s/%s/%s/availability", c.cfg.DiscoveryPrefix, c.cfg.Component, c.cfg.NodeName)
	discoveryTopic := fmt.Sprintf("%s/%s/%s/%s/config", c.cfg.DiscoveryPrefix, c.cfg.Component, c.cfg.NodeName, sanitizedImage)
	stateTopic := fmt.Sprintf("%s/%s/%s/%s/state", c.cfg.DiscoveryPrefix, c.cfg.Component, c.cfg.NodeName, sanitizedImage)

	broker := fmt.Sprintf("%s://%s:%d", c.cfg.Scheme, c.cfg.Host, c.cfg.Port)
	opts := MQTT.NewClientOptions().
		AddBroker(broker).
		SetClientID(c.cfg.Client).
		SetWill(availabilityTopic, "offline", byte(c.cfg.QoS), true).
		// Re-arm availability on every successful (re)connection. paho
		// auto-reconnects transparently after a drop, and those reconnects
		// never re-enter the Send() connect branch below — so publishing
		// "online" here is the only place that reliably clears a retained
		// "offline" LWT. Pairs with SetWill to give HA accurate liveness.
		SetOnConnectHandler(func(client MQTT.Client) {
			client.Publish(availabilityTopic, byte(c.cfg.QoS), true, "online")
		})
	opts.Username = username
	opts.Password = password

	if c.mqttClient == nil {
		c.mqttClient = MQTT.NewClient(opts)
	}
	if !c.mqttClient.IsConnected() {
		if token := c.mqttClient.Connect(); token.Wait() && token.Error() != nil {
			c.mqttClient = nil
			return token.Error()
		}
	}

	// Create & publish the discovery message
	discoveryPayload := map[string]interface{}{
		"state_topic":        stateTopic,
		"name":               extractedName,
		"title":              imageStr,
		"unique_id":          sanitizedImage,
		"availability_topic": availabilityTopic,
		"icon":               "mdi:docker",
		"device": map[string]interface{}{
			"identifiers":  c.cfg.NodeName,
			"name":         c.cfg.NodeName,
			"manufacturer": "DIUN - Docker Image Update Notifier",
		},
	}
	payloadBytes, err := json.Marshal(discoveryPayload)
	if err != nil {
		return err
	}
	if token := c.mqttClient.Publish(discoveryTopic, byte(c.cfg.QoS), true, payloadBytes); token.Wait() && token.Error() != nil {
		return token.Error()
	}

	// Prepare the state payload.
	//
	// Home Assistant marks an `update` entity "on" iff installed_version !=
	// latest_version. Comparing the image *tag* is useless for tag-pinned
	// images (:beta, :release, :main, :9, :alpine ...): the tag never changes
	// even when the digest behind it does, so those images would never report
	// an update. Encode the digest as "<tag>@<short-digest>" instead.
	//
	// PrevManifest.Digest is the digest Diun last recorded in its DB;
	// Manifest.Digest is the freshly fetched registry digest. Both come from
	// the same registry source so they are directly comparable (unlike a
	// container's RepoDigest, which can be a different manifest-list entry).
	// On an update the two differ and the entity turns on; for new or
	// unchanged images they match and it stays off.
	tag := entry.Image.Tag
	if tag == "" {
		tag = "latest"
	}
	latestVersion := tag + "@" + getLast8Chars(entry.Manifest.Digest.String())
	installedVersion := latestVersion
	if entry.PrevManifest.Digest != "" {
		installedVersion = tag + "@" + getLast8Chars(entry.PrevManifest.Digest.String())
	}

	statePayload := map[string]interface{}{
		"installed_version": installedVersion,
		"latest_version":    latestVersion,
	}
	if entry.Image.HubLink != "" {
		statePayload["release_url"] = entry.Image.HubLink
	}
	statePayloadBytes, err := json.Marshal(statePayload)
	if err != nil {
		return err
	}
	if token := c.mqttClient.Publish(stateTopic, byte(c.cfg.QoS), true, statePayloadBytes); token.Wait() && token.Error() != nil {
		return token.Error()
	}

	return nil
}

// Close disconnects the MQTT client gracefully
func (c *Client) Close() {
	if c.mqttClient != nil && c.mqttClient.IsConnected() {
		c.mqttClient.Disconnect(250)
	}
}
