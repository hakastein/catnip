<?php

namespace Shop;

use Acme\Contract;

class Cart implements Contract
{
    public array $items = [];

    public function add(string $item): void
    {
        $this->items[] = $item;
    }

    public function sync(): void
    {
    }
}
