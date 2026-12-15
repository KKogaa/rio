package services

import (
	"github.com/KKogaa/rio/internal/core/entities"
)

type RequestFacade struct {
	fileService    *FileService
	requestService *RequestService
}

func NewRequestFacade(fileService *FileService, requestService *RequestService) *RequestFacade {
	return &RequestFacade{
		fileService:    fileService,
		requestService: requestService,
	}
}

func (r *RequestFacade) Send(name string) (entities.Request, entities.Response, error) {
	request, err := r.fileService.SearchForSpec(name)
	if err != nil {
		return entities.Request{}, entities.Response{}, err
	}

	response, err := r.requestService.MakeRequest(request)
	if err != nil {
		return entities.Request{}, entities.Response{}, err
	}

	return request, response, nil
}

func (r *RequestFacade) SendByPath(path string) (entities.Request, entities.Response, error) {
	request, err := r.fileService.GetRequestFromFile(path)
	if err != nil {
		return entities.Request{}, entities.Response{}, err
	}

	response, err := r.requestService.MakeRequest(request)
	if err != nil {
		return entities.Request{}, entities.Response{}, err
	}

	return request, response, nil
}
