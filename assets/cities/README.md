# Real city data

The `*.osm.gz` files hold building footprints, heights, roof shapes, streets,
railways, water, parks and trees for the centres of a few cities, converted
by `cmd/osmfetch` from OpenStreetMap:

    cd cmd/osmfetch && go build -o osmfetch .
    curl -O https://download.bbbike.org/osm/bbbike/London/London.osm.pbf
    ./osmfetch -pbf London.osm.pbf -out ../../assets/cities london

(`-pbf` reads a BBBike or Geofabrik extract; without it the tool queries the
Overpass API.) Each city gets `<name>.osm.gz`, the detailed centre, and
`<name>.ring.png`, a 10 m land-use map of the wider city. In each byte, the
low nibble is the ground class and the high nibble is building coverage.

Map data © OpenStreetMap contributors. The data is available under the Open
Database License (ODbL) 1.0: https://www.openstreetmap.org/copyright
These files are a derived database and are likewise made available under the
ODbL.
