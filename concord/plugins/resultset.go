// Copyright (C) 2025 The Concord Authors.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//    http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package plugins

import (
	"errors"

	"github.com/cybergarage/go-concord/concord/coordinator"
)

// objectResultSet is a result set of objects which have already been read.
type objectResultSet struct {
	objs []coordinator.Object
	pos  int
}

func newObjectResultSet(objs []coordinator.Object) coordinator.ResultSet {
	return &objectResultSet{
		objs: objs,
		pos:  -1,
	}
}

// Next moves the cursor forward next object from its current position.
func (rs *objectResultSet) Next() bool {
	if len(rs.objs) <= rs.pos+1 {
		return false
	}
	rs.pos++
	return true
}

// Object returns an object in the current position.
func (rs *objectResultSet) Object() (coordinator.Object, error) {
	if rs.pos < 0 {
		return nil, errors.New("Next() is not called")
	}
	return rs.objs[rs.pos], nil
}

// Err returns the error, if any, that was encountered during iteration.
func (rs *objectResultSet) Err() error {
	return nil
}

// Close closes this result set.
func (rs *objectResultSet) Close() error {
	return nil
}
