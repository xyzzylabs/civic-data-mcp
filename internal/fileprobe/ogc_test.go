package fileprobe

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

const ogcWMS = `<WMS_Capabilities version="1.3.0" xmlns="http://www.opengis.net/wms">
 <Capability><Request><GetCapabilities/><GetMap>
 <Format>image/png</Format><Format>image/png</Format>
 <DCPType><HTTP><Get><OnlineResource href="https://unused.invalid/"/></Get></HTTP></DCPType>
 </GetMap><GetFeatureInfo><Format>text/plain</Format></GetFeatureInfo></Request>
 <Exception><Format>XML</Format></Exception>
 <Layer><CRS>EPSG:4326</CRS>
 <Layer><Name>basé</Name><CRS>EPSG:3857</CRS>
 <Layer><Name>child</Name><CRS>EPSG:4326</CRS>
 <EX_GeographicBoundingBox>
 <westBoundLongitude>1</westBoundLongitude><eastBoundLongitude>2</eastBoundLongitude>
 <southBoundLatitude>40</southBoundLatitude><northBoundLatitude>41</northBoundLatitude>
 </EX_GeographicBoundingBox></Layer></Layer>
 <Layer><Name>second</Name><BoundingBox CRS="EPSG:4326" minx="42" miny="1" maxx="43" maxy="2"/></Layer>
 <EX_GeographicBoundingBox>
 <westBoundLongitude>-1</westBoundLongitude><eastBoundLongitude>3</eastBoundLongitude>
 <southBoundLatitude>39</southBoundLatitude><northBoundLatitude>42</northBoundLatitude>
 </EX_GeographicBoundingBox>
 </Layer></Capability></WMS_Capabilities>`

func TestOGCWMS(t *testing.T) {
	s, err := Capabilities([]byte(ogcWMS), "wms")
	want := []Layer{
		{"basé", []string{"EPSG:4326", "EPSG:3857"}, [4]float64{-1, 39, 3, 42}},
		{"child", []string{"EPSG:4326", "EPSG:3857"}, [4]float64{1, 40, 2, 41}},
		{"second", []string{"EPSG:4326"}, [4]float64{-1, 39, 3, 42}},
	}
	if err != nil || s.Version != "1.3.0" || !reflect.DeepEqual(s.Layers, want) || !slices.Equal(s.Formats, []string{"image/png"}) || !slices.Equal(s.Operations, []string{"GetCapabilities", "GetMap", "GetFeatureInfo"}) {
		t.Fatal(s, err)
	}

	legacy := `<!DOCTYPE WMT_MS_Capabilities SYSTEM "https://unused.invalid/wms.dtd">
 <WMT_MS_Capabilities version="1.1.1"><Capability><Layer>
 <SRS>EPSG:4326 EPSG:3857</SRS><LatLonBoundingBox minx="-1" miny="39" maxx="3" maxy="42"/>
 <Layer><Name>basé</Name></Layer>
 </Layer></Capability></WMT_MS_Capabilities>`
	s, err = Capabilities([]byte(legacy), "wms")
	if err != nil || s.Version != "1.1.1" || !reflect.DeepEqual(s.Layers, want[:1]) {
		t.Fatal(s, err)
	}
}

const ogcWMTS = `<Capabilities xmlns="http://www.opengis.net/wmts/1.0" xmlns:o="http://www.opengis.net/ows/1.1" version="1.0.0">
 <o:OperationsMetadata><o:Operation name="GetTile"/></o:OperationsMetadata>
 <Contents><Layer><o:Identifier>sample</o:Identifier>
 <o:WGS84BoundingBox><o:LowerCorner>1 41</o:LowerCorner><o:UpperCorner>3 42</o:UpperCorner></o:WGS84BoundingBox>
 <Style><o:Identifier>other</o:Identifier></Style><Style isDefault="true"><o:Identifier>base</o:Identifier></Style>
 <Format>image/png</Format><TileMatrixSetLink><TileMatrixSet>local</TileMatrixSet>
 <TileMatrixSetLimits><TileMatrixLimits><TileMatrix>near</TileMatrix>
 <MinTileCol>0</MinTileCol><MaxTileCol>8</MaxTileCol><MinTileRow>0</MinTileRow><MaxTileRow>5</MaxTileRow>
 </TileMatrixLimits></TileMatrixSetLimits></TileMatrixSetLink></Layer>
 <TileMatrixSet><o:Identifier>local</o:Identifier><o:SupportedCRS>urn:ogc:def:crs:EPSG::3857</o:SupportedCRS>
 <TileMatrix><o:Identifier>near</o:Identifier><ScaleDenominator>35000</ScaleDenominator>
 <TopLeftCorner>220000 5085000</TopLeftCorner><TileWidth>256</TileWidth><TileHeight>256</TileHeight>
 <MatrixWidth>20</MatrixWidth><MatrixHeight>10</MatrixHeight></TileMatrix></TileMatrixSet>
 </Contents></Capabilities>`

func TestOGCWMTS(t *testing.T) {
	s, err := Capabilities([]byte(ogcWMTS), "wmts")
	want := TileSet{"sample", "base", "local", "near", 8, 5, 256, 256}
	if err != nil || !slices.Equal(s.TileSets, []TileSet{want}) || len(s.Layers) != 1 || s.Layers[0].Bounds != [4]float64{1, 41, 3, 42} || !slices.Equal(s.Layers[0].CRS, []string{"urn:ogc:def:crs:EPSG::3857"}) {
		t.Fatal(s, err)
	}
	for _, change := range [][2]string{
		{">8</MaxTileCol>", ">7</MaxTileCol>"}, {">5</MaxTileRow>", ">4</MaxTileRow>"},
		{"<MatrixWidth>20", "<MatrixWidth>8"}, {"<TileWidth>256", "<TileWidth>2000"},
		{"35000", "NaN"}, {"220000 5085000", "Inf 1"}, {"3 42", "2 42"}, {"3857", "9999"},
	} {
		body := strings.Replace(ogcWMTS, change[0], change[1], 1)
		s, e := Capabilities([]byte(body), "wmts")
		if e != nil || len(s.Layers) != 1 || len(s.TileSets) != 0 {
			t.Errorf("unexpected tile for %s: %v %v", change[0], s, e)
		}
	}
}

const ogcCSW = `<csw:Capabilities xmlns:csw="http://www.opengis.net/cat/csw/2.0.2" xmlns:o="http://www.opengis.net/ows" version="2.0.2">
 <o:OperationsMetadata><o:Operation name="GetRecords"><o:Parameter name="outputFormat">
 <o:Value>text/xml</o:Value></o:Parameter></o:Operation></o:OperationsMetadata></csw:Capabilities>`

const ogcPage = `<GetRecordsResponse xmlns="http://www.opengis.net/cat/csw/2.0.2" xmlns:dc="http://purl.org/dc/elements/1.1/">
 <SearchResults numberOfRecordsMatched="300" numberOfRecordsReturned="2">
 <BriefRecord><dc:identifier>one</dc:identifier></BriefRecord>
 <Record><dc:identifier>two</dc:identifier></Record></SearchResults></GetRecordsResponse>`

func TestOGCCatalogue(t *testing.T) {
	s, err := Capabilities([]byte(ogcCSW), "csw")
	if err != nil || len(s.Layers) != 0 || !slices.Equal(s.Formats, []string{"text/xml"}) || !slices.Equal(s.Operations, []string{"GetRecords"}) {
		t.Fatal(s, err)
	}
	if n, err := CatalogueRecords([]byte(ogcPage)); n != 2 || err != nil {
		t.Fatal(n, err)
	}
	hits := strings.Replace(ogcPage[:strings.Index(ogcPage, "<BriefRecord>")], `numberOfRecordsReturned="2"`, `numberOfRecordsReturned="0"`, 1) + "</SearchResults></GetRecordsResponse>"
	if n, err := CatalogueRecords([]byte(hits)); n != 0 || err != nil {
		t.Fatal(n, err)
	}
	for _, body := range []string{ogcCSW, strings.Replace(ogcPage, ">two<", ">one<", 1), strings.Replace(ogcPage, `numberOfRecordsReturned="2"`, `numberOfRecordsReturned="3"`, 1), "<ExceptionReport/>", ogcPage[:len(ogcPage)-1], strings.Replace(ogcPage, ">two<", ">  <", 1), strings.ReplaceAll(ogcPage, "dc:identifier", "dc:title"), strings.ReplaceAll(ogcPage, "dc:identifier", "identifier")} {
		if n, err := CatalogueRecords([]byte(body)); err == nil || n != 0 {
			t.Fatal("accepted invalid catalogue response")
		}
	}
}

func TestOGCRefusals(t *testing.T) {
	for _, body := range []string{
		"", ogcCSW, ogcWMTS, ogcWMS + ogcWMS, ogcWMS + "invalid", ogcWMS[:len(ogcWMS)-1],
		"<ServiceExceptionReport/>", "<html/>", strings.Replace(ogcWMS, "<Layer>", "<Layer><Exception/>", 1), strings.Repeat("x", 4<<20+1),
		`<!DOCTYPE WMS_Capabilities [<!ENTITY x "test">]>` + ogcWMS,
		strings.Replace(ogcWMS, "1.3.0", "9.0.0", 1), strings.Replace(ogcWMS, "1.3.0\"", `1.3.0" version="1.3.0"`, 1),
		strings.Replace(ogcWMS, "basé", strings.Repeat("a", 513), 1),
		strings.Replace(ogcWMS, "basé", "https://unused.invalid/", 1),
		strings.Replace(ogcWMS, ">40<", ">NaN<", 1), strings.Replace(ogcWMS, ">40<", ">43<", 1),
		strings.Replace(ogcWMS, ">42<", ">120<", 1),
		strings.Replace(ogcWMS, "basé", strings.Repeat("<a>", 50)+strings.Repeat("</a>", 50), 1),
	} {
		if s, err := Capabilities([]byte(body), "wms"); err == nil || !reflect.DeepEqual(s, Service{}) {
			t.Fatal("accepted invalid capabilities")
		}
	}
}
