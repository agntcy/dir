// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	storev1 "github.com/agntcy/dir/api/store/v1"
	"github.com/agntcy/dir/server/types"
	"github.com/agntcy/dir/utils/grpcerr"
	"github.com/agntcy/dir/utils/logging"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var syncLogger = logging.Logger("controller/sync")

// syncCtlr implements the SyncService gRPC interface.
type syncCtlr struct {
	storev1.UnimplementedSyncServiceServer
	db   types.DatabaseAPI
	opts types.APIOptions
}

// NewSyncController creates a new sync controller.
func NewSyncController(db types.DatabaseAPI, opts types.APIOptions) storev1.SyncServiceServer {
	return &syncCtlr{
		db:   db,
		opts: opts,
	}
}

func (c *syncCtlr) CreateSync(ctx context.Context, req *storev1.CreateSyncRequest) (*storev1.CreateSyncResponse, error) {
	syncLogger.Debug("Called sync controller's CreateSync method")

	remoteURL := req.GetRemoteDirectoryUrl()
	registryURL := req.GetRemoteRegistryUrl()

	if remoteURL == "" && registryURL == "" {
		return nil, status.Errorf(codes.InvalidArgument, "at least one of remote_directory_url or remote_registry_url must be provided")
	}

	if remoteURL != "" {
		if err := validateURL(remoteURL); err != nil {
			return nil, status.Errorf(codes.InvalidArgument, "invalid remote directory URL: %v", err)
		}
	}

	if registryURL != "" {
		if err := validateURL(registryURL); err != nil {
			return nil, status.Errorf(codes.InvalidArgument, "invalid remote registry URL: %v", err)
		}
	}

	id, err := c.db.CreateSync(remoteURL, req.GetCids(), registryURL, req.GetRepositoryName())
	if err != nil {
		return nil, fmt.Errorf("failed to create sync: %w", err)
	}

	syncLogger.Debug("Sync created successfully")

	return &storev1.CreateSyncResponse{
		SyncId: id,
	}, nil
}

func (c *syncCtlr) ListSyncs(req *storev1.ListSyncsRequest, srv storev1.SyncService_ListSyncsServer) error {
	syncLogger.Debug("Called sync controller's ListSyncs method", "req", req)

	syncs, err := c.db.GetSyncs(int(req.GetOffset()), int(req.GetLimit()))
	if err != nil {
		return fmt.Errorf("failed to list syncs: %w", err)
	}

	for _, sync := range syncs {
		syncLogger.Debug("Sending sync object", "sync_id", sync.GetID(), "status", sync.GetStatus())

		if err := srv.Send(&storev1.ListSyncsItem{
			SyncId:             sync.GetID(),
			RemoteDirectoryUrl: sync.GetRemoteDirectoryURL(),
			Status:             sync.GetStatus(),
			RemoteRegistryUrl:  sync.GetRemoteRegistryURL(),
			RepositoryName:     sync.GetRepositoryName(),
		}); err != nil {
			return grpcerr.Wrap(err, codes.Internal, "failed to send sync object")
		}
	}

	syncLogger.Debug("Finished sending sync objects")

	return nil
}

func (c *syncCtlr) GetSync(_ context.Context, req *storev1.GetSyncRequest) (*storev1.GetSyncResponse, error) {
	syncLogger.Debug("Called sync controller's GetSync method", "req", req)

	syncObj, err := c.db.GetSyncByID(req.GetSyncId())
	if err != nil {
		return nil, fmt.Errorf("failed to get sync by ID: %w", err)
	}

	return &storev1.GetSyncResponse{
		SyncId:             syncObj.GetID(),
		RemoteDirectoryUrl: syncObj.GetRemoteDirectoryURL(),
		Status:             syncObj.GetStatus(),
		RemoteRegistryUrl:  syncObj.GetRemoteRegistryURL(),
		RepositoryName:     syncObj.GetRepositoryName(),
	}, nil
}

func (c *syncCtlr) DeleteSync(_ context.Context, req *storev1.DeleteSyncRequest) (*storev1.DeleteSyncResponse, error) {
	syncLogger.Debug("Called sync controller's DeleteSync method", "req", req)

	// Get the sync to check its current status
	syncObj, err := c.db.GetSyncByID(req.GetSyncId())
	if err != nil {
		return nil, fmt.Errorf("failed to get sync: %w", err)
	}

	// Only syncs in PENDING state can be marked for deletion
	if syncObj.GetStatus() != storev1.SyncStatus_SYNC_STATUS_PENDING {
		return nil, status.Errorf(codes.InvalidArgument, "only syncs in PENDING state can be marked for deletion")
	}

	// Mark sync for deletion - the reconciler will pick this up
	if err := c.db.UpdateSyncStatus(req.GetSyncId(), storev1.SyncStatus_SYNC_STATUS_DELETE_PENDING); err != nil {
		return nil, fmt.Errorf("failed to mark sync for deletion: %w", err)
	}

	syncLogger.Debug("Sync marked for deletion", "sync_id", req.GetSyncId())

	return &storev1.DeleteSyncResponse{}, nil
}

// RequestRegistryCredentials handles requests for registry authentication credentials.
func (c *syncCtlr) RequestRegistryCredentials(_ context.Context, req *storev1.RequestRegistryCredentialsRequest) (*storev1.RequestRegistryCredentialsResponse, error) {
	syncLogger.Debug("Called sync controller's RequestRegistryCredentials method", "req", req)

	// Get OCI configuration to determine registry details
	ociConfig := c.opts.Config().Store.OCI
	syncConfig := c.opts.Config().Sync

	// Advertise the externally reachable endpoint, which falls back to the
	// dialed address when no separate advertised address is configured.
	registryAddress, err := ociConfig.GetAdvertisedRegistryAddress()
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "%v", err)
	}

	return &storev1.RequestRegistryCredentialsResponse{
		Success:         true,
		RegistryAddress: registryAddress,
		RepositoryName:  ociConfig.GetRepositoryName(),
		Credentials: &storev1.RequestRegistryCredentialsResponse_BasicAuth{
			BasicAuth: &storev1.BasicAuthCredentials{
				Username: syncConfig.AuthConfig.Username,
				Password: syncConfig.AuthConfig.Password,
			},
		},
		Insecure: ociConfig.GetAdvertisedInsecure(),
	}, nil
}

// validateURL validates that a URL has a valid scheme and hostname.
func validateURL(rawURL string) error {
	if rawURL == "" {
		return errors.New("URL is required")
	}

	// If the URL doesn't have a scheme, treat it as a raw host:port
	if !strings.Contains(rawURL, "://") {
		// Validate that it looks like host:port
		if !strings.Contains(rawURL, ":") {
			return errors.New("URL must include port (e.g., 'host:port' or 'http://host:port')")
		}

		return nil
	}

	// Parse as full URL
	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("failed to parse URL: %w", err)
	}

	// Only allow http and https schemes
	if parsedURL.Scheme != "http" && parsedURL.Scheme != "https" {
		return fmt.Errorf("unsupported scheme '%s', only 'http' and 'https' are supported", parsedURL.Scheme)
	}

	// Validate hostname
	if parsedURL.Hostname() == "" {
		return errors.New("URL must include a hostname")
	}

	return nil
}
