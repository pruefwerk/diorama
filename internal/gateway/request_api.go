package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"text/template"

	"diorama/internal/config"
	"diorama/internal/core"
	"diorama/internal/templatefuncs"
	"diorama/internal/topicprofile"
)

const deviceListVisibility = "device-list"

type DeviceListRequest struct {
	Operation string `json:"operation"`
	Resource  string `json:"resource"`
}

type RequestError struct {
	Operation string       `json:"operation"`
	Resource  string       `json:"resource"`
	Status    string       `json:"status"`
	Error     RequestFault `json:"error"`
}

type RequestFault struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type DeviceProjection struct {
	Manufacturer string `json:"manufacturer"`
	SerialNumber string `json:"serialNumber"`
	DeviceType   string `json:"deviceType"`
	Version      int    `json:"version"`
}

type DeviceListTemplateData struct {
	GatewayID string
	RequestID string
	Devices   []DeviceProjection
}

func (g *Actor) handleDeviceListRequest(_ context.Context, event core.Event, requestID string) ([]core.Action, error) {
	if !g.isOnlineAndConnected() {
		g.trace.RecordIgnored(event, "gateway_offline_no_response")
		return nil, nil
	}
	var req DeviceListRequest
	if err := json.Unmarshal(event.Payload, &req); err != nil {
		return g.invalidDeviceListRequest(requestID), nil
	}
	if req.Operation == "list" && req.Resource == "devices" {
		return g.respondDeviceList(requestID), nil
	}
	return g.invalidDeviceListRequest(requestID), nil
}

func (g *Actor) respondDeviceList(requestID string) []core.Action {
	refs := g.topology.BoundDevices(g.id, "meter-radio", deviceListVisibility)
	data := DeviceListTemplateData{GatewayID: g.id, RequestID: requestID}
	for _, ref := range refs {
		d := g.devices[ref.ID]
		if d == nil {
			continue
		}
		identity := d.Identity()
		data.Devices = append(data.Devices, DeviceProjection{Manufacturer: identity.Manufacturer, SerialNumber: identity.SerialNumber, DeviceType: identity.DeviceType, Version: identity.Version})
	}
	payload, err := renderPayloadTemplate(g.cfg.Templates.DeviceListResponse, data)
	if err != nil {
		return g.requestError(requestID, "template_error", err.Error())
	}
	return []core.Action{publishAction(g.id, core.MQTTPublish{Topic: topicprofile.DeviceListResponse(g.id, requestID), Payload: payload, QoS: 0, Retain: false})}
}

func (g *Actor) requestError(requestID string, code string, message string) []core.Action {
	payload, _ := json.Marshal(RequestError{Operation: "list", Resource: "devices", Status: "error", Error: RequestFault{Code: code, Message: message}})
	return []core.Action{publishAction(g.id, core.MQTTPublish{Topic: topicprofile.DeviceListResponse(g.id, requestID), Payload: payload, QoS: 0, Retain: false})}
}

func (g *Actor) invalidDeviceListRequest(requestID string) []core.Action {
	return g.requestError(requestID, "invalid_request", "payload does not match accepted MVP request schema")
}

func renderPayloadTemplate(spec config.PayloadTemplate, data DeviceListTemplateData) ([]byte, error) {
	tpl, err := template.New("device-list-response").Funcs(templatefuncs.FuncMap()).Parse(spec.Content)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := tpl.Execute(&buf, data); err != nil {
		return nil, err
	}
	if spec.Encoding == "json" && !json.Valid(buf.Bytes()) {
		return nil, fmt.Errorf("rendered template is not valid JSON")
	}
	return buf.Bytes(), nil
}
