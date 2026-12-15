package services

import (
	"github.com/KKogaa/rio/internal/core"
	"github.com/KKogaa/rio/internal/core/entities"
)

type FileService struct {
	store core.Store
}

func NewFileService() *FileService {
	return &FileService{store: core.NewFileStore()}
}

func (f *FileService) GetRequestFromFile(path string) (entities.Request, error) {
	return f.store.Load(path)
}

func (f *FileService) CreateRequestFile(filename string, name string, method string, url string) (string, error) {
	req := entities.Request{
		Name:    name,
		Method:  method,
		Body:    map[string]any{},
		Headers: map[string]string{},
		URL:     url,
	}
	return f.store.Save(filename, req)
}

func (f *FileService) SearchCwd() ([]entities.Spec, error) {
	return f.store.List(".")
}

func (f *FileService) SearchForSpec(name string) (entities.Request, error) {
	spec, err := f.store.FindByName(".", name)
	if err != nil {
		return entities.Request{}, err
	}
	return spec.Request, nil
}
