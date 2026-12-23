package main

import (
	"errors"
	"net/http"
	"slices"
)

var (
	errStudioMemoryNone     error = studioMemoryError("No memory store is named.")
	errStudioMemoryNoStore  error = studioMemoryError("No such memory store.")
	errStudioMemoryNoEntry  error = studioMemoryError("No such record.")
	errStudioMemoryNoShared error = studioMemoryError("No shared rules file.")
	errStudioNoLane               = errors.New("No such lane.")

	errStudioMemoryUnread    error = studioMemoryError("The memory store cannot be read.")
	errStudioMemoryShareRead error = studioMemoryError("The shared rules file cannot be read safely.")
	errStudioLaneUnread            = errors.New("The lane record cannot be read.")
)

var studioNotThereAnswers = []error{
	errStudioMemoryNone,
	errStudioMemoryNoStore,
	errStudioMemoryNoEntry,
	errStudioMemoryNoShared,
	errStudioNoLane,
}

func studioMemoryErrorStatus(err error) int {
	if slices.Contains(studioNotThereAnswers, err) {
		return http.StatusNotFound
	}
	return http.StatusServiceUnavailable
}

func studioLaneErrorStatus(err error, otherwise int) int {
	switch {
	case errors.Is(err, errStudioNoLane):
		return http.StatusNotFound
	case errors.Is(err, errStudioLaneUnread):
		return http.StatusServiceUnavailable
	}
	return otherwise
}
