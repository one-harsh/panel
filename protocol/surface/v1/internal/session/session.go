// Package session holds either side of a version 1 session to the contract
// and to what was declared at initialize.
package session

import (
	"encoding/json"
	"fmt"
	"sync"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

type Side int

const (
	Calling Side = iota
	Answering
)

type Session struct {
	side    Side
	schemas schemas

	mu       sync.Mutex
	declared *surfacev1.Capabilities
	version  surfacev1.Version
}

func New(side Side) (*Session, error) {
	s, err := compiled()
	if err != nil {
		return nil, fmt.Errorf("the protocol's contract: %w", err)
	}
	return &Session{side: side, schemas: s}, nil
}

func (s *Session) Params(method string, params json.RawMessage) (json.RawMessage, error) {
	if err := s.validParams(method, params); err != nil {
		return nil, err
	}
	return s.declaredParams(method, params)
}

func (s *Session) Result(method string, params, result json.RawMessage) (json.RawMessage, error) {
	result, err := s.declaredReads(method, result)
	if err != nil {
		return nil, err
	}
	version, declaration, err := versionAgreed(method, params, result)
	if err != nil {
		return nil, err
	}
	if err := s.validResult(method, result); err != nil {
		return nil, err
	}
	s.record(version, declaration)
	return result, nil
}
