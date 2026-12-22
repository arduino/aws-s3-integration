package tsextractor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"testing"
	"time"

	iotMocks "github.com/arduino/aws-s3-integration/internal/iot/mocks"
	iotclient "github.com/arduino/iot-client-go/v2"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
)

func TestTimeAlignment_HourlyTimeWindows(t *testing.T) {
	// Test the time alignment with hourly time windows, not aligned
	nowTruncated := time.Now().UTC().Truncate(time.Duration(300) * time.Second).Add(-time.Duration(300) * time.Second)
	fromTuncated := nowTruncated.Add(-time.Hour)
	from, to := computeTimeAlignment(300, 60, false)
	assert.Equal(t, int64(3600), to.Unix()-from.Unix())
	assert.Equal(t, nowTruncated, to)
	assert.Equal(t, fromTuncated, from)
}

func TestTimeAlignment_HourlyTimeWindows_aligned(t *testing.T) {
	// Test the time alignment with hourly time windows, complete last hour
	nowTruncated := time.Now().UTC().Truncate(time.Hour)
	fromTuncated := nowTruncated.Add(-time.Hour)
	from, to := computeTimeAlignment(300, 60, true)
	assert.Equal(t, int64(3600), to.Unix()-from.Unix())
	assert.Equal(t, nowTruncated, to)
	assert.Equal(t, fromTuncated, from)
}

func TestTimeAlignment_15minTimeWindows(t *testing.T) {
	// Test the time alignment with hourly time windows
	from, to := computeTimeAlignment(3600, 15, false)
	assert.Equal(t, int64(900), to.Unix()-from.Unix())
}

func TestTimeAlignment_15min_HourlyTimeWindows(t *testing.T) {
	// Test the time alignment with hourly time windows and 15min resolution
	from, to := computeTimeAlignment(900, 60, false)
	assert.Equal(t, int64(3600), to.Unix()-from.Unix())
}

func TestTimeAlignment_5min_HourlyTimeWindows(t *testing.T) {
	// Test the time alignment with hourly time windows and 5min resolution
	from, to := computeTimeAlignment(300, 60, false)
	assert.Equal(t, int64(3600), to.Unix()-from.Unix())
}

func TestTimeAlignment_raw_HourlyTimeWindows(t *testing.T) {
	// Test the time alignment with hourly time windows and 5min resolution
	from, to := computeTimeAlignment(-1, 60, false)
	assert.Equal(t, int64(3600), to.Unix()-from.Unix())
}

func toPtr(val string) *string {
	return &val
}

func TestExtractionFlow_defaultAggregation(t *testing.T) {
	logger := logrus.NewEntry(logrus.New())
	ctx := context.Background()

	thingId := "91f30213-2bd7-480a-b1dc-f31b01840e7e"
	propertyId := "c86f4ed9-7f52-4bd3-bdc6-b2936bec68ac"
	propertyStringId := "a86f4ed9-7f52-4bd3-bdc6-b2936bec68bb"
	propertyIdOnChange := "b77f4ed5-7f52-4bd3-bdc6-b2936bec12de"

	// Init client
	iotcl := iotMocks.NewAPI(t)

	// Time series data extraction mock
	now := time.Now()
	responses := []iotclient.ArduinoSeriesResponse{
		{
			Aggregation: toPtr("AVG"),
			Query:       fmt.Sprintf("property.%s", propertyId),
			Times:       []time.Time{now.Add(-time.Minute * 1), now},
			Values:      []float64{1.0, 2.0},
			CountValues: 2,
		},
	}
	samples := iotclient.ArduinoSeriesBatch{
		Responses: responses,
	}
	iotcl.On("GetTimeSeriesByThing", ctx, thingId, mock.Anything, mock.Anything, int64(300), "AVG").Return(&samples, false, nil)

	// Time series sampling mock
	sampledResponse := []iotclient.ArduinoSeriesSampledResponse{
		{
			Query:       fmt.Sprintf("property.%s", propertyStringId),
			Times:       []time.Time{now.Add(-time.Minute * 2), now.Add(-time.Minute * 1), now},
			Values:      []any{"a", "b", "c"},
			CountValues: 3,
		},
	}
	samplesSampled := iotclient.ArduinoSeriesBatchSampled{
		Responses: sampledResponse,
	}
	iotcl.On("GetTimeSeriesStringSampling", ctx, []string{propertyStringId}, mock.Anything, mock.Anything, int32(300)).Return(&samplesSampled, false, nil)

	tsextractorClient := New(iotcl, logger)

	lastValueTime := now.Add(-time.Minute * 1)
	propCount := int64(3)
	thingsMap := make(map[string]iotclient.ArduinoThing)
	thingsMap[thingId] = iotclient.ArduinoThing{
		Id:   thingId,
		Name: "test",
		Properties: []iotclient.ArduinoProperty{
			{
				Name: "ptest",
				Id:   propertyId,
				Type: "FLOAT",
			},
			{
				Name: "pstringVar",
				Id:   propertyStringId,
				Type: "CHARSTRING",
			},
			{
				Name:           "pOnChange",
				Id:             propertyIdOnChange,
				Type:           "FLOAT",
				UpdateStrategy: "ON_CHANGE",
				LastValue:      2.34,
				ValueUpdatedAt: &lastValueTime,
			},
		},
		PropertiesCount: &propCount,
	}

	writer, from, err := tsextractorClient.ExportTSToFile(ctx, 60, thingsMap, 300, "AVG", false)
	assert.NoError(t, err)
	assert.NotNil(t, writer)
	assert.NotNil(t, from)

	writer.Close()
	defer writer.Delete()

	outF, err := os.Open(writer.GetFilePath())
	assert.NoError(t, err)
	defer outF.Close()
	content, err := io.ReadAll(outF)
	assert.NoError(t, err)

	t.Log(string(content))

	entries := []string{
		"timestamp,thing_id,thing_name,property_id,property_name,property_type,value,aggregation_statistic",
		"91f30213-2bd7-480a-b1dc-f31b01840e7e,test,c86f4ed9-7f52-4bd3-bdc6-b2936bec68ac,ptest,FLOAT,1,AVG",
		"91f30213-2bd7-480a-b1dc-f31b01840e7e,test,c86f4ed9-7f52-4bd3-bdc6-b2936bec68ac,ptest,FLOAT,2,AVG",
		"91f30213-2bd7-480a-b1dc-f31b01840e7e,test,a86f4ed9-7f52-4bd3-bdc6-b2936bec68bb,pstringVar,CHARSTRING,a,",
		"91f30213-2bd7-480a-b1dc-f31b01840e7e,test,a86f4ed9-7f52-4bd3-bdc6-b2936bec68bb,pstringVar,CHARSTRING,b,",
		"91f30213-2bd7-480a-b1dc-f31b01840e7e,test,a86f4ed9-7f52-4bd3-bdc6-b2936bec68bb,pstringVar,CHARSTRING,c,",
		"91f30213-2bd7-480a-b1dc-f31b01840e7e,test,b77f4ed5-7f52-4bd3-bdc6-b2936bec12de,pOnChange,FLOAT,2.34,LAST_VALUE",
	}
	for _, entry := range entries {
		assert.Contains(t, string(content), entry)
	}
}

func TestExtractionFlow_rawResolution(t *testing.T) {
	logger := logrus.NewEntry(logrus.New())
	ctx := context.Background()

	thingId := "91f30213-2bd7-480a-b1dc-f31b01840e7e"
	propertyId := "c86f4ed9-7f52-4bd3-bdc6-b2936bec68ac"
	propertyStringId := "a86f4ed9-7f52-4bd3-bdc6-b2936bec68bb"
	propertyIdOnChange := "b77f4ed5-7f52-4bd3-bdc6-b2936bec12de"
	propertyIdNotImport := "b88f4ed5-7f52-4bd3-bdc6-b2936bec12de"

	// Init client
	iotcl := iotMocks.NewAPI(t)

	// Time series data extraction mock
	now := time.Now()
	responses := []iotclient.ArduinoSeriesRawResponse{
		{
			Query:       fmt.Sprintf("property.%s", propertyId),
			Times:       []time.Time{now.Add(-time.Minute * 1), now},
			Values:      []any{1.0, 2.0},
			CountValues: 2,
		},
		{
			Query:       fmt.Sprintf("property.%s", propertyStringId),
			Times:       []time.Time{now.Add(-time.Minute * 2), now.Add(-time.Minute * 1), now},
			Values:      []any{"a", "b", "c"},
			CountValues: 3,
		},
	}
	samples := iotclient.ArduinoSeriesRawBatch{
		Responses: responses,
	}
	iotcl.On("GetRawTimeSeriesByThing", ctx, thingId, mock.Anything, mock.Anything).Return(&samples, false, nil)

	tsextractorClient := New(iotcl, logger)

	lastValueTime := now.Add(-time.Minute * 1)
	propCount := int64(3)
	thingsMap := make(map[string]iotclient.ArduinoThing)
	thingsMap[thingId] = iotclient.ArduinoThing{
		Id:   thingId,
		Name: "test",
		Properties: []iotclient.ArduinoProperty{
			{
				Name: "ptest",
				Id:   propertyId,
				Type: "FLOAT",
			},
			{
				Name: "pstringVar",
				Id:   propertyStringId,
				Type: "CHARSTRING",
			},
			{
				Name:           "pOnChange",
				Id:             propertyIdOnChange,
				Type:           "FLOAT",
				UpdateStrategy: "ON_CHANGE",
				LastValue:      2.34,
				ValueUpdatedAt: &lastValueTime,
			},
			{
				Name:           "pNOIMPORT",
				Id:             propertyIdNotImport,
				Type:           "SCHEDULER",
				UpdateStrategy: "ON_CHANGE",
				LastValue:      "{}",
				ValueUpdatedAt: &lastValueTime,
			},
		},
		PropertiesCount: &propCount,
	}

	writer, from, err := tsextractorClient.ExportTSToFile(ctx, 60, thingsMap, -1, "", false)
	assert.NoError(t, err)
	assert.NotNil(t, writer)
	assert.NotNil(t, from)

	writer.Close()
	defer writer.Delete()

	outF, err := os.Open(writer.GetFilePath())
	assert.NoError(t, err)
	defer outF.Close()
	content, err := io.ReadAll(outF)
	assert.NoError(t, err)

	t.Log(string(content))

	entries := []string{
		"timestamp,thing_id,thing_name,property_id,property_name,property_type,value",
		"91f30213-2bd7-480a-b1dc-f31b01840e7e,test,c86f4ed9-7f52-4bd3-bdc6-b2936bec68ac,ptest,FLOAT,1",
		"91f30213-2bd7-480a-b1dc-f31b01840e7e,test,c86f4ed9-7f52-4bd3-bdc6-b2936bec68ac,ptest,FLOAT,2",
		"91f30213-2bd7-480a-b1dc-f31b01840e7e,test,a86f4ed9-7f52-4bd3-bdc6-b2936bec68bb,pstringVar,CHARSTRING,a",
		"91f30213-2bd7-480a-b1dc-f31b01840e7e,test,a86f4ed9-7f52-4bd3-bdc6-b2936bec68bb,pstringVar,CHARSTRING,b",
		"91f30213-2bd7-480a-b1dc-f31b01840e7e,test,a86f4ed9-7f52-4bd3-bdc6-b2936bec68bb,pstringVar,CHARSTRING,c",
		"91f30213-2bd7-480a-b1dc-f31b01840e7e,test,b77f4ed5-7f52-4bd3-bdc6-b2936bec12de,pOnChange,FLOAT,2.34",
	}
	for _, entry := range entries {
		assert.Contains(t, string(content), entry)
		assert.NotContains(t, string(content), "pNOIMPORT")
	}
}

func floatThings(ids ...string) map[string]iotclient.ArduinoThing {
	things := make(map[string]iotclient.ArduinoThing, len(ids))
	for _, id := range ids {
		things[id] = iotclient.ArduinoThing{
			Id:         id,
			Name:       id,
			Properties: []iotclient.ArduinoProperty{{Id: "prop-" + id, Name: "temperature", Type: "FLOAT"}},
		}
	}
	return things
}

func TestExtractionFlow_partialFailure(t *testing.T) {
	iotcl := iotMocks.NewAPI(t)
	iotcl.On("GetTimeSeriesByThing", mock.Anything, "broken", mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return(nil, false, errors.New("api error"))
	iotcl.On("GetTimeSeriesByThing", mock.Anything, "ok", mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return(&iotclient.ArduinoSeriesBatch{Responses: []iotclient.ArduinoSeriesResponse{
			{Query: "property.prop-ok", Times: []time.Time{time.Now()}, Values: []float64{1.5}, CountValues: 1},
		}}, false, nil)

	writer, _, err := New(iotcl, logrus.NewEntry(logrus.New())).
		ExportTSToFile(context.Background(), 60, floatThings("broken", "ok"), 300, "AVG", false)
	assert.EqualError(t, err, "data export failed for 1 of 2 things")
	assert.NotNil(t, writer)
	defer writer.Delete()
	writer.Close()

	content, err := os.ReadFile(writer.GetFilePath())
	assert.NoError(t, err)
	assert.Contains(t, string(content), "prop-ok")
}

// Meaningful only with the race detector enabled
func TestExtractionFlow_concurrentThings(t *testing.T) {
	iotcl := iotMocks.NewAPI(t)
	iotcl.On("GetTimeSeriesByThing", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		After(20*time.Millisecond).
		Return(&iotclient.ArduinoSeriesBatch{}, false, nil)

	writer, _, err := New(iotcl, logrus.NewEntry(logrus.New())).
		ExportTSToFile(context.Background(), 60, floatThings("a", "b", "c", "d", "e", "f"), 300, "AVG", false)
	assert.NoError(t, err)
	defer writer.Delete()
	writer.Close()
}
