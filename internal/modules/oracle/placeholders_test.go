package oracle

import "testing"

func TestExpandPlaceholders(t *testing.T) {
	creds := Credentials{
		TenancyOcid:   "ocid1.tenancy.oc1..ten",
		CompartmentID: "ocid1.compartment.oc1..comp",
	}
	got := expandPlaceholders("/20160918/instances?compartmentId={compartment_id}&tenancy={tenancy_id}", creds, "")
	if got != "/20160918/instances?compartmentId=ocid1.compartment.oc1..comp&tenancy=ocid1.tenancy.oc1..ten" {
		t.Fatalf("got %q", got)
	}
	got = expandPlaceholders("{compartmentId}", creds, "ocid1.compartment.oc1..override")
	if got != "ocid1.compartment.oc1..override" {
		t.Fatalf("override got %q", got)
	}
}
