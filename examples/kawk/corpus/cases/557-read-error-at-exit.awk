BEGIN { print (getline x < "."), (getline x < "."); print "after" }
END { print "end", NR }
