// Package discordmsg reads channel messages without failing on component
// types discordgo does not know yet.
//
// discordgo v0.28.1 (and v0.29) returns "unknown component type" for new
// components such as type 20 (Checkpoint). This is temporary until discordgo
// accepts unknown component types. The components array is dropped. Author,
// content, timestamps, attachments, embeds, mentions, and referenced messages stay.
package discordmsg

import (
	"encoding/json"
	"errors"
	"net/url"
	"strconv"

	"github.com/bwmarrin/discordgo"
)

// ChannelMessages is GET /channels/{id}/messages with unknown components removed.
func ChannelMessages(s *discordgo.Session, channelID string, limit int, beforeID, afterID, aroundID string) ([]*discordgo.Message, error) {
	if s == nil {
		return nil, errors.New("no session")
	}
	uri := discordgo.EndpointChannelMessages(channelID)
	v := url.Values{}
	if limit > 0 {
		v.Set("limit", strconv.Itoa(limit))
	}
	if afterID != "" {
		v.Set("after", afterID)
	}
	if beforeID != "" {
		v.Set("before", beforeID)
	}
	if aroundID != "" {
		v.Set("around", aroundID)
	}
	if len(v) > 0 {
		uri += "?" + v.Encode()
	}
	body, err := s.RequestWithBucketID("GET", uri, nil, discordgo.EndpointChannelMessages(channelID))
	if err != nil {
		return nil, err
	}
	return DecodeMessages(body)
}

// ChannelMessage is GET /channels/{id}/messages/{id} with unknown components removed.
func ChannelMessage(s *discordgo.Session, channelID, messageID string) (*discordgo.Message, error) {
	if s == nil {
		return nil, errors.New("no session")
	}
	body, err := s.RequestWithBucketID("GET", discordgo.EndpointChannelMessage(channelID, messageID), nil, discordgo.EndpointChannelMessage(channelID, ""))
	if err != nil {
		return nil, err
	}
	return DecodeMessage(body)
}

// DecodeMessages unmarshals a channel history payload.
func DecodeMessages(body []byte) ([]*discordgo.Message, error) {
	cleaned, err := stripComponents(body)
	if err != nil {
		return nil, err
	}
	var msgs []*discordgo.Message
	if err := json.Unmarshal(cleaned, &msgs); err != nil {
		return nil, err
	}
	return msgs, nil
}

// DecodeMessage unmarshals one message payload.
func DecodeMessage(body []byte) (*discordgo.Message, error) {
	cleaned, err := stripComponents(body)
	if err != nil {
		return nil, err
	}
	var msg discordgo.Message
	if err := json.Unmarshal(cleaned, &msg); err != nil {
		return nil, err
	}
	return &msg, nil
}

// stripComponents removes every "components" field, including those nested in
// referenced_message and message_snapshots, so discordgo does not try to
// decode unknown component types.
func stripComponents(raw []byte) ([]byte, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return raw, nil
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err
	}
	dropComponents(v)
	return json.Marshal(v)
}

func dropComponents(v any) {
	switch t := v.(type) {
	case map[string]any:
		delete(t, "components")
		for _, child := range t {
			dropComponents(child)
		}
	case []any:
		for _, child := range t {
			dropComponents(child)
		}
	}
}
