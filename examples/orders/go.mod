module example.local/orders

go 1.23

require example.local/orders/fake v0.0.0

replace example.local/orders/fake => ./fake
