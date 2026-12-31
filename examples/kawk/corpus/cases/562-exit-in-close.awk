function f() { exit 3 }
BEGIN { getline v < "."; close("." f()) }
END { print "END ran" }
