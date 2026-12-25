package acquire

import (
	"github.com/xyzzylabs/civic-data-mcp/internal/directory"
	"github.com/xyzzylabs/civic-data-mcp/internal/packs"
)

type CitiesRequest = directory.CitiesRequest
type CitiesResult = directory.CitiesResult
type City = directory.City
type Search = directory.Search
type Inventory = directory.Inventory
type Entry = directory.Entry

func (a Engine) directory() directory.Directory {
	return directory.New(append([]packs.Pack{a.Pack}, a.Other...))
}

func (a Engine) Cities(root string, q CitiesRequest) (CitiesResult, error) {
	return a.directory().Cities(root, q)
}

func (a Engine) Discover(root string, q Search) (Inventory, error) {
	return a.directory().Discover(root, q)
}
