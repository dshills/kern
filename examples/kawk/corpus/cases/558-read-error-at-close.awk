BEGIN { print (getline < "."); print close("."); print "not reached" }
END { print "not reached" }
