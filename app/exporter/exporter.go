// This file is part of arduino aws-s3-integration.
//
// Copyright 2024 ARDUINO SA (http://www.arduino.cc/)
//
// This software is released under the Mozilla Public License Version 2.0,
// which covers the main part of aws-s3-integration.
// The terms of this license can be found at:
// https://www.mozilla.org/media/MPL/2.0/index.815ca599c9df.txt
//
// You can be released from the requirements of the above licenses by purchasing
// a commercial license. Buying such a license is mandatory if you want to
// modify or otherwise use the software for commercial activities involving the
// Arduino software without disclosing the source code of your own applications.
// To purchase a commercial license, send an email to license@arduino.cc.

package exporter

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/arduino/aws-s3-integration/business/tsextractor"
	"github.com/arduino/aws-s3-integration/internal/iot"
	"github.com/arduino/aws-s3-integration/internal/s3"
	"github.com/arduino/aws-s3-integration/internal/utils"
	iotclient "github.com/arduino/iot-client-go/v2"
	"github.com/sirupsen/logrus"
)

type samplesExporter struct {
	iotClient             *iot.Client
	logger                *logrus.Entry
	tagsF                 *string
	compress              bool
	enableAlignTimeWindow bool
}

func New(key, secret, orgid string, tagsF *string, compress, enableAlignTimeWindow bool, logger *logrus.Entry) (*samplesExporter, error) {
	iotcl, err := iot.NewClient(key, secret, orgid)
	if err != nil {
		return nil, err
	}

	return &samplesExporter{
		iotClient:             iotcl,
		logger:                logger,
		tagsF:                 tagsF,
		compress:              compress,
		enableAlignTimeWindow: enableAlignTimeWindow,
	}, nil
}

// StartExporter extracts the samples of all matching things and uploads them to S3.
// If the extraction fails for some things, the samples of the other ones are
// uploaded anyway and an error is returned.
func (s *samplesExporter) StartExporter(
	ctx context.Context,
	resolution, timeWindowMinutes int,
	destinationS3Bucket string,
	aggregationStat string) error {

	if s.tagsF != nil {
		s.logger.Infoln("Filtering things linked to configured account using tags: ", *s.tagsF)
	} else {
		s.logger.Infoln("Importing all things linked to configured account")
	}

	things, err := s.iotClient.ThingList(ctx, nil, nil, true, utils.ParseTags(s.tagsF))
	if err != nil {
		return err
	}
	thingsMap := make(map[string]iotclient.ArduinoThing, len(things))
	for _, thing := range things {
		s.logger.Infoln("  Thing: ", thing.Id, thing.Name)
		thingsMap[thing.Id] = thing
	}

	// Extract data points from thing and push to S3
	tsextractorClient := tsextractor.New(s.iotClient, s.logger)

	// Open s3 output writer
	s3cl, err := s3.NewS3Client(destinationS3Bucket)
	if err != nil {
		return err
	}

	writer, from, exportErr := tsextractorClient.ExportTSToFile(ctx, timeWindowMinutes, thingsMap, resolution, aggregationStat, s.enableAlignTimeWindow)
	if writer == nil {
		return exportErr
	}
	writer.Close()
	defer writer.Delete()

	if exportErr != nil {
		s.logger.Error("Error exporting time series samples: ", exportErr)
		if writer.RecordCount() == 0 {
			return exportErr
		}
		s.logger.Warn("Uploading partial data")
	}

	fileToUpload := writer.GetFilePath()
	destinationKeyFormat := "%s/%s.csv"
	if s.compress {
		s.logger.Infof("Compressing file: %s\n", fileToUpload)
		compressedFile, err := utils.GzipFileCompression(fileToUpload)
		if err != nil {
			return errors.Join(exportErr, err)
		}
		fileToUpload = compressedFile
		s.logger.Infof("Generated compressed file: %s\n", fileToUpload)
		destinationKeyFormat = "%s/%s.csv.gz"
		defer func(f string) { os.Remove(f) }(fileToUpload)
	}

	destinationKey := fmt.Sprintf(destinationKeyFormat, from.Format("2006-01-02"), from.Format("2006-01-02-15-04"))
	s.logger.Infof("Uploading file %s to bucket %s/%s\n", fileToUpload, s3cl.DestinationBucket(), destinationKey)
	if err := s3cl.WriteFile(ctx, destinationKey, fileToUpload); err != nil {
		return errors.Join(exportErr, err)
	}

	return exportErr
}
